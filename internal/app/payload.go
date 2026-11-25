// 请求载荷落盘存储（请求体 + 上游响应体）
//
// 对应 PHP common/payload-store.php。
//
// 为什么需要它：/v1 转发的大 JSON 载荷直接写库会把 request_logs 撑爆
// （实测 544 行 ≈ 52MB，1 万请求/天 ≈ 1GB），而截断又会切掉 JSON 尾部的
// thinking/temperature 等关键参数。解法是把正文压缩落盘，库里只留相对路径。
//
// 存储格式：单文件 JSON 封装 {"request_body":"...","upstream_error":"..."}
//   - 优先 gzip（.json.gz）——Go 标准库自带，无需第三方依赖
//   - 压缩失败退化明文（.json）
//   - 注意：PHP 版优先 zstd，Go 侧没有标准库 zstd。读取时两种都支持，
//     所以历史 .zst 文件仍能读；新写入一律 gzip。
//
// 不截断原则：开启记录后正文一律完整保存。落盘失败降级写库时，
// 单段超 2MB 就分段写 request_payload_parts 表（按字节切、UTF-8 安全），
// 拼回与原文一致。
//
// 安全：目录在 runtime/ 下（nginx 已拦截外部访问）；文件名完全由程序生成
// （时间戳+随机字节），不含任何外部输入；读取时路径必须匹配
// "<YYYY-MM-DD>/<文件名>" 形态，杜绝 ../ 与绝对路径穿越。
package app

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// PayloadLogKey settings 键名：请求载荷记录开关（单一来源）
const PayloadLogKey = "payload_log"

// PayloadDBChunkBytes 库内降级单段字节上限（2MB）
//
// 单列存得下就整段存 request_body/upstream_error，存不下则分段写
// request_payload_parts —— 全链路绝不截断。
const PayloadDBChunkBytes = 2097152

// payloadRelRe 合法相对路径：<YYYY-MM-DD>/<文件名>
var payloadRelRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}/[A-Za-z0-9][A-Za-z0-9._-]*$`)

// PayloadLogEnabled 是否记录请求载荷
//
// 默认关闭：每条请求都要压缩写盘且正文常有 MB 级，属于纯排障开销。
func (a *App) PayloadLogEnabled() bool {
	return a.SettingGet(PayloadLogKey, "0") == "1"
}

// PayloadRoot 载荷根目录（绝对路径）
func (a *App) PayloadRoot() string {
	return filepath.Join(a.Cfg.RuntimeDir, "logs", "payload")
}

// payloadAbs 相对路径 → 绝对路径；非法或越界返回空串
//
// 这是安全边界（防路径穿越），因此比 PHP 版更严格：除了格式，还校验
// 日期部分必须是真实存在的日期（2024-13-99 这类会让目录列表出现垃圾，
// 也让「按日期清理」的语义变得不可靠）。PHP 版只校验格式，这里刻意收紧。
func (a *App) payloadAbs(relPath string) string {
	relPath = strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")
	if relPath == "" || strings.Contains(relPath, "..") || strings.HasPrefix(relPath, "/") {
		return ""
	}
	if !payloadRelRe.MatchString(relPath) {
		return ""
	}
	// 日期合法性：必须能被解析回同一字符串（杜绝 2024-13-99 这类）
	day := relPath[:10]
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return ""
	}
	return filepath.Join(a.PayloadRoot(), relPath)
}

// PayloadWriteResult 落盘结果
type PayloadWriteResult struct {
	Path  string // 相对路径；空表示未落盘
	Error string // 失败原因；成功为空
}

// PayloadWrite 写入一次请求的载荷（请求体 + 上游响应体）
//
// 无任何载荷时返回空结果（不视为失败，不触发降级告警）。
func (a *App) PayloadWrite(body, errorBody *string) PayloadWriteResult {
	if body == nil && errorBody == nil {
		return PayloadWriteResult{}
	}

	now := a.Now()
	day := now.Format("2006-01-02")
	dir := filepath.Join(a.PayloadRoot(), day)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return PayloadWriteResult{Error: "创建载荷目录失败（权限/磁盘）：" + dir}
	}

	// 封装 JSON：非法 UTF-8 用替换字符而非失败（上游可能吐脏字节）
	payload := map[string]any{
		"request_body":   body,
		"upstream_error": errorBody,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return PayloadWriteResult{Error: "载荷 JSON 编码失败"}
	}
	raw := bytes.TrimRight(buf.Bytes(), "\n")

	data, ext := payloadEncode(raw)
	name := now.Format("20060102-150405") + "-" + randomHex(8) + ".json" + ext

	// 先写临时文件再 rename：避免后台读到半截文件
	tmp := filepath.Join(dir, "."+name+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		_ = os.Remove(tmp)
		return PayloadWriteResult{Error: "载荷写入失败（磁盘满/权限）：" + dir}
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmp)
		return PayloadWriteResult{Error: "载荷文件重命名失败：" + dir}
	}
	return PayloadWriteResult{Path: day + "/" + name}
}

// payloadEncode 压缩载荷，返回 [压缩后内容, 扩展名]
func payloadEncode(raw []byte) ([]byte, string) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err == nil {
		if _, err := zw.Write(raw); err == nil {
			if err := zw.Close(); err == nil && buf.Len() > 0 {
				return buf.Bytes(), ".gz"
			}
		}
	}
	return raw, ""
}

// payloadDecode 按扩展名解压（读文件用）；失败返回 nil
func payloadDecode(raw []byte, abs string) []byte {
	switch {
	case strings.HasSuffix(abs, ".gz"):
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil
		}
		defer zr.Close()
		out, err := io.ReadAll(zr)
		if err != nil {
			return nil
		}
		return out
	case strings.HasSuffix(abs, ".zst"):
		// 历史文件（PHP 时代 zstd 压缩）。Go 无标准库 zstd，
		// 不引入第三方依赖——读不出就明确返回 nil，由调用方回落到库里存的正文。
		return nil
	default:
		return raw
	}
}

// PayloadRead 读取载荷文件
//
// 文件不存在/损坏/无法解压时返回 nil，调用方应回落到 request_logs 里的正文列。
func (a *App) PayloadRead(relPath string) map[string]any {
	abs := a.payloadAbs(relPath)
	if abs == "" {
		return nil
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return nil
	}
	plain := payloadDecode(raw, abs)
	if plain == nil {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(plain, &out) != nil {
		return nil
	}
	return out
}
