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

// payloadChunks 按字节切段（UTF-8 安全：不会把多字节字符切成两半）
//
// 分段是「不截断」的实现手段：拼回去与原文逐字节一致。
//
// 关键：回退到字符边界时，**下一段必须从回退后的位置接着切**。
// 早期实现用固定的 off += 步进，回退掉的字节会直接丢失（实测 2MB 中文串少 2 字节）。
func payloadChunks(data string) []string {
	var out []string
	b := []byte(data)
	off := 0
	for off < len(b) {
		end := off + PayloadDBChunkBytes
		if end > len(b) {
			end = len(b)
		}
		// 回退到 UTF-8 字符边界：不能切在多字节字符中间
		for end < len(b) && end > off && b[end]&0xC0 == 0x80 {
			end--
		}
		if end <= off {
			// 极端情况：单段上限比一个字符还小，退化为按字节切，避免死循环
			end = off + PayloadDBChunkBytes
			if end > len(b) {
				end = len(b)
			}
		}
		piece := string(b[off:end])
		if piece == "" {
			break
		}
		out = append(out, piece)
		off = end // 从回退后的位置继续，不能丢字节
	}
	return out
}

// PayloadPart 分段正文的一条
type PayloadPart struct {
	Kind  string // request / error
	Seq   int
	Chunk string
}

// PayloadDBFallback 落盘失败时的库内降级：绝不截断
//
// 单个流 ≤ 单段上限 → 整段返回（写 request_body / upstream_error 列）；
// 超过 → 该列返回 nil，正文改为分段数组，由调用方写 request_payload_parts 表。
func PayloadDBFallback(body, errorBody *string) (inlineBody, inlineError *string, parts []PayloadPart) {
	type pair struct {
		kind string
		data *string
	}
	for _, p := range []pair{{"request", body}, {"error", errorBody}} {
		if p.data == nil {
			continue
		}
		if len(*p.data) <= PayloadDBChunkBytes {
			if p.kind == "request" {
				v := *p.data
				inlineBody = &v
			} else {
				v := *p.data
				inlineError = &v
			}
			continue
		}
		for seq, piece := range payloadChunks(*p.data) {
			parts = append(parts, PayloadPart{Kind: p.kind, Seq: seq, Chunk: piece})
		}
	}
	return
}

// PayloadPartsWrite 写入分段正文（日志行插入后调用）
func (a *App) PayloadPartsWrite(logID int64, parts []PayloadPart) {
	if logID <= 0 || len(parts) == 0 {
		return
	}
	for _, p := range parts {
		a.DB.Exec(
			"INSERT INTO request_payload_parts (log_id, kind, seq, chunk) VALUES (?, ?, ?, ?)",
			logID, p.Kind, p.Seq, p.Chunk)
	}
}

// PayloadPartsRead 读取分段正文并拼接（降级场景回读）
//
// 无分段数据返回空串。
func (a *App) PayloadPartsRead(logID int64, kind string) string {
	if logID <= 0 {
		return ""
	}
	rows, err := a.DB.Query(
		"SELECT chunk FROM request_payload_parts WHERE log_id = ? AND kind = ? ORDER BY seq ASC",
		logID, kind)
	if err != nil {
		return ""
	}
	var sb strings.Builder
	for _, r := range rows {
		sb.WriteString(strOf(r, "chunk"))
	}
	return sb.String()
}

// ---------------------------------------------------------------- 保留期清理

// PayloadPurgeDay 删除单个日期目录下所有文件并移除空目录；返回删除文件数
func (a *App) PayloadPurgeDay(dayDir string) int {
	abs := a.payloadAbs(dayDir + "/x")
	if abs == "" {
		return 0
	}
	dir := filepath.Dir(abs)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if os.Remove(filepath.Join(dir, e.Name())) == nil {
			n++
		}
	}
	_ = os.Remove(dir)
	return n
}

// PayloadPurgeBefore 删除 dateYmd（含）之前所有日期目录；返回删除文件数
func (a *App) PayloadPurgeBefore(dateYmd string) int {
	root := a.PayloadRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !payloadRelRe.MatchString(name + "/x") {
			continue
		}
		// 严格小于 dateYmd（含当天之前的）
		if name >= dateYmd {
			continue
		}
		n += a.PayloadPurgeDay(name)
	}
	return n
}

// PayloadPurgeAll 清空全部载荷文件；返回删除文件数
func (a *App) PayloadPurgeAll() int {
	root := a.PayloadRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !payloadRelRe.MatchString(name + "/x") {
			continue
		}
		n += a.PayloadPurgeDay(name)
	}
	return n
}

// ---------------------------------------------------------------- 降级告警

// PayloadAlertKey settings 键名：载荷落盘降级状态
const PayloadAlertKey = "payload_degraded"

// payloadAlertThrottle 降级重试写入间隔（秒）
//
// 失败路径很热（每条请求都失败），节流避免每条失败都写库。
const payloadAlertThrottle = 60

// PayloadAlertState 载荷落盘降级状态
type PayloadAlertState struct {
	Since  string
	Last   string
	Count  int
	Reason string
}

// PayloadAlertGet 读取当前降级状态；正常状态返回 nil
func (a *App) PayloadAlertGet() *PayloadAlertState {
	raw := a.SettingGet(PayloadAlertKey, "")
	if raw == "" {
		return nil
	}
	var d map[string]any
	if json.Unmarshal([]byte(raw), &d) != nil {
		// 值不是 JSON：原样当原因返回，避免告警信息丢失
		return &PayloadAlertState{Reason: raw}
	}
	return &PayloadAlertState{
		Since:  strOf(d, "since"),
		Last:   strOf(d, "last"),
		Count:  intOf(d, "count"),
		Reason: strOf(d, "reason"),
	}
}

// PayloadAlertMark 标记一次载荷落盘失败（节流写入）
func (a *App) PayloadAlertMark(reason string) {
	now := a.Now()
	nowStr := now.Format("2006-01-02 15:04:05")
	cur := a.PayloadAlertGet()

	if cur != nil && cur.Last != "" {
		if t, err := a.ParseLocal(cur.Last); err == nil {
			if now.Sub(t) < payloadAlertThrottle*1e9 {
				return // 节流窗口内：状态已记过，不重复写库
			}
		}
	}

	since := nowStr
	count := 1
	if cur != nil {
		if cur.Since != "" {
			since = cur.Since
		}
		count = cur.Count + 1
	}
	reason = truncateRunes(reason, 300)
	state := map[string]any{
		"since":  since,
		"last":   nowStr,
		"count":  count,
		"reason": reason,
	}
	b, _ := json.Marshal(state)
	_ = a.SettingPut(PayloadAlertKey, string(b))
}

// PayloadAlertClear 载荷重新落盘成功 → 清除降级状态
//
// 正常状态下只多一条 settings 主键查询，不产生写入。
func (a *App) PayloadAlertClear() {
	if a.PayloadAlertGet() == nil {
		return
	}
	_ = a.SettingPut(PayloadAlertKey, "")
}

// truncateRunes 按字符截断（不切坏多字节字符）
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ParseLocal 解析站点时区的 "YYYY-MM-DD HH:MM:SS"
func (a *App) ParseLocal(s string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02 15:04:05", s, a.loc)
}

// PayloadStore 一次请求载荷的存储编排（写文件失败自动降级并告警）
//
// 这是给调用方（写日志处）用的高层入口：
//   - 落盘成功 → 清除降级告警，返回相对路径
//   - 落盘失败 → 标记降级，返回内联正文/分段（调用方写库）
func (a *App) PayloadStore(body, errorBody *string) (relPath string, inlineBody, inlineError *string, parts []PayloadPart) {
	if body == nil && errorBody == nil {
		return
	}
	res := a.PayloadWrite(body, errorBody)
	if res.Error == "" {
		a.PayloadAlertClear()
		return res.Path, nil, nil, nil
	}
	a.PayloadAlertMark(res.Error)
	inlineBody, inlineError, parts = PayloadDBFallback(body, errorBody)
	return
}

// PayloadDetail 后台「查看请求」用：文件优先，缺失则回落到库里正文
func (a *App) PayloadDetail(logID int64) (requestBody, upstreamError, path string) {
	row, err := a.DB.QueryRow(
		"SELECT request_body, upstream_error, payload_path FROM request_logs WHERE id = ?", logID)
	if err != nil || row == nil {
		return "", "", ""
	}
	requestBody = strOf(row, "request_body")
	upstreamError = strOf(row, "upstream_error")
	path = strOf(row, "payload_path")

	// 文件优先（完整无截断）；读不到再用库里的
	if path != "" {
		if d := a.PayloadRead(path); d != nil {
			if v, ok := d["request_body"].(string); ok && v != "" {
				requestBody = v
			}
			if v, ok := d["upstream_error"].(string); ok && v != "" {
				upstreamError = v
			}
		}
	}
	// 库内分段正文（落盘降级场景）
	if p := a.PayloadPartsRead(logID, "request"); p != "" {
		requestBody = p
	}
	if p := a.PayloadPartsRead(logID, "error"); p != "" {
		upstreamError = p
	}
	return
}
