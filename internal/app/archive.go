// 日志归档：把过期请求日志 / 载荷文件 / 调试与结构化日志压缩归档并登记索引。
//
// 安全顺序：先写归档文件 → 校验 sha256 与 gzip 可读 → 写 log_archive_index →
// 才删除原始行/文件；任一步失败都保留原数据，不改原表。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 归档相关 settings 键与默认值
const (
	// SettingLogArchiveEnabled 日志归档总开关（默认 0=关闭）
	SettingLogArchiveEnabled = "log_archive_enabled"
	// SettingLogArchiveDir 归档子目录（相对 RuntimeDir，默认 archive）
	SettingLogArchiveDir = "log_archive_dir"
	// DefaultLogArchiveDir 默认归档子目录名
	DefaultLogArchiveDir = "archive"
)

// 归档类型（与 log_archive_index.archive_type 一致）
const (
	ArchiveTypeRequestLogs   = "request_logs"
	ArchiveTypePayload       = "payload"
	ArchiveTypeDebugLog      = "debug_log"
	ArchiveTypeStructuredLog = "structured_log"
)

// 归档批量与上限：单轮最多导出多少批，避免一次占满 IO
const (
	archiveRowBatch   = 2000
	archiveMaxBatches = 20
	archiveDeleteStep = 500
)

// logArchiveMarkKey 每日归档的幂等标记键
const logArchiveMarkKey = "archive:logs"

// errArchiveDBUnavailable 数据库不可用时归档直接返回该错误（不 panic）
var errArchiveDBUnavailable = errors.New("归档跳过：数据库不可用")

// ArchiveEnabled 是否开启日志归档（默认关闭）
func (a *App) ArchiveEnabled() bool {
	return a.SettingGet(SettingLogArchiveEnabled, "0") == "1"
}

// archiveSubdir 归档子目录名（相对 RuntimeDir）；拒绝绝对路径与 .. 越界
func (a *App) archiveSubdir() string {
	dir := strings.TrimSpace(a.SettingGet(SettingLogArchiveDir, DefaultLogArchiveDir))
	if dir == "" {
		return DefaultLogArchiveDir
	}
	dir = filepath.ToSlash(filepath.Clean(dir))
	if strings.HasPrefix(dir, "/") || dir == ".." || strings.HasPrefix(dir, "../") || strings.Contains(dir, "/../") {
		return DefaultLogArchiveDir
	}
	return dir
}

// ArchiveDir 归档目录绝对路径；未配置 RuntimeDir 返回空串
func (a *App) ArchiveDir() string {
	if a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return ""
	}
	return filepath.Join(a.Cfg.RuntimeDir, filepath.FromSlash(a.archiveSubdir()))
}

// archiveWriteResult 一次归档落盘的结果
type archiveWriteResult struct {
	Abs      string // 绝对路径
	Rel      string // 相对 RuntimeDir 的路径（写入索引）
	Checksum string // 文件 sha256（小写十六进制）
	Bytes    int64  // 文件字节数
}

// archiveFileName 生成归档文件名：<类型>-<时间>-<随机>.ext
func (a *App) archiveFileName(archiveType, ext string) string {
	return archiveType + "-" + a.Now().Format("20060102-150405") + "-" + randomHex(8) + ext
}

// finalizeArchive 落盘收尾：rename 正式文件 + 写 sha256 旁路文件 + 计算大小
func (a *App) finalizeArchive(tmpPath, absPath, relPath string) (archiveWriteResult, error) {
	if err := os.Rename(tmpPath, absPath); err != nil {
		_ = os.Remove(tmpPath)
		return archiveWriteResult{}, fmt.Errorf("归档文件重命名失败：%w", err)
	}
	res := archiveWriteResult{Abs: absPath, Rel: relPath}
	f, err := os.Open(absPath)
	if err != nil {
		return res, fmt.Errorf("打开归档文件失败：%w", err)
	}
	h := sha256.New()
	n, copyErr := io.Copy(h, f)
	_ = f.Close()
	if copyErr != nil {
		return res, fmt.Errorf("计算归档校验和失败：%w", copyErr)
	}
	res.Bytes = n
	res.Checksum = hex.EncodeToString(h.Sum(nil))
	if err := os.WriteFile(absPath+".sha256", []byte(res.Checksum+"\n"), 0o600); err != nil {
		return res, fmt.Errorf("写入校验文件失败：%w", err)
	}
	return res, nil
}

// writeJSONLArchive 把 request_logs 行写成 gzip JSONL（每行一个 JSON 对象）
func (a *App) writeJSONLArchive(rows []map[string]any) (archiveWriteResult, error) {
	dir := a.ArchiveDir()
	if dir == "" {
		return archiveWriteResult{}, errors.New("归档目录未配置（RuntimeDir 为空）")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return archiveWriteResult{}, fmt.Errorf("创建归档目录失败：%w", err)
	}
	name := a.archiveFileName(ArchiveTypeRequestLogs, ".jsonl.gz")
	abs := filepath.Join(dir, name)
	rel := filepath.ToSlash(filepath.Join(a.archiveSubdir(), name))
	tmp := abs + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return archiveWriteResult{}, fmt.Errorf("创建归档临时文件失败：%w", err)
	}
	zw := gzip.NewWriter(f)
	for _, row := range rows {
		line, err := json.Marshal(row)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmp)
			return archiveWriteResult{}, fmt.Errorf("归档行序列化失败：%w", err)
		}
		if _, err := zw.Write(append(line, '\n')); err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmp)
			return archiveWriteResult{}, fmt.Errorf("写入归档失败：%w", err)
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return archiveWriteResult{}, fmt.Errorf("关闭 gzip 失败：%w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return archiveWriteResult{}, fmt.Errorf("关闭归档文件失败：%w", err)
	}
	return a.finalizeArchive(tmp, abs, rel)
}

// writeTarGzArchive 把若干文件打成 tar.gz（条目名为相对 baseDir 的路径）
func (a *App) writeTarGzArchive(archiveType string, files []string, baseDir string) (archiveWriteResult, error) {
	dir := a.ArchiveDir()
	if dir == "" {
		return archiveWriteResult{}, errors.New("归档目录未配置（RuntimeDir 为空）")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return archiveWriteResult{}, fmt.Errorf("创建归档目录失败：%w", err)
	}
	name := a.archiveFileName(archiveType, ".tar.gz")
	abs := filepath.Join(dir, name)
	rel := filepath.ToSlash(filepath.Join(a.archiveSubdir(), name))
	tmp := abs + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return archiveWriteResult{}, fmt.Errorf("创建归档临时文件失败：%w", err)
	}
	fail := func(e error) (archiveWriteResult, error) {
		_ = f.Close()
		_ = os.Remove(tmp)
		return archiveWriteResult{}, e
	}
	zw := gzip.NewWriter(f)
	tw := tar.NewWriter(zw)
	for _, src := range files {
		entry, err := filepath.Rel(baseDir, src)
		if err != nil || entry == ".." || strings.HasPrefix(entry, ".."+string(filepath.Separator)) {
			continue
		}
		info, err := os.Stat(src)
		if err != nil || info.IsDir() {
			continue
		}
		hdr := &tar.Header{
			Name:    filepath.ToSlash(entry),
			Mode:    0o600,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return fail(fmt.Errorf("写归档头失败：%w", err))
		}
		in, err := os.Open(src)
		if err != nil {
			return fail(fmt.Errorf("读取待归档文件失败：%w", err))
		}
		_, copyErr := io.Copy(tw, in)
		_ = in.Close()
		if copyErr != nil {
			return fail(fmt.Errorf("写入归档失败：%w", copyErr))
		}
	}
	if err := tw.Close(); err != nil {
		return fail(fmt.Errorf("关闭 tar 失败：%w", err))
	}
	if err := zw.Close(); err != nil {
		return fail(fmt.Errorf("关闭 gzip 失败：%w", err))
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return archiveWriteResult{}, fmt.Errorf("关闭归档文件失败：%w", err)
	}
	return a.finalizeArchive(tmp, abs, rel)
}

// VerifyArchiveFile 校验归档文件：sha256 旁路文件一致且 gzip 可完整解压
func VerifyArchiveFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("读取归档文件失败：%w", err)
	}
	h := sha256.New()
	_, copyErr := io.Copy(h, f)
	_ = f.Close()
	if copyErr != nil {
		return fmt.Errorf("计算归档校验和失败：%w", copyErr)
	}
	got := hex.EncodeToString(h.Sum(nil))
	raw, err := os.ReadFile(path + ".sha256")
	if err != nil {
		return fmt.Errorf("读取校验文件失败：%w", err)
	}
	want := strings.TrimSpace(string(raw))
	if i := strings.IndexAny(want, " \t"); i > 0 {
		want = want[:i]
	}
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("sha256 校验失败：期望 %s 实际 %s", want, got)
	}
	f2, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("打开归档文件失败：%w", err)
	}
	defer f2.Close()
	zr, err := gzip.NewReader(f2)
	if err != nil {
		return fmt.Errorf("gzip 打开失败：%w", err)
	}
	defer zr.Close()
	if _, err := io.Copy(io.Discard, zr); err != nil {
		return fmt.Errorf("gzip 解压失败：%w", err)
	}
	return nil
}

// insertArchiveIndex 写一行 log_archive_index（表由迁移脚本创建，这里只写 SQL）
func (a *App) insertArchiveIndex(archiveType, periodStart, periodEnd, relPath string, rows, bytesN int64, checksum string) error {
	if a.DB == nil {
		return errArchiveDBUnavailable
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO log_archive_index (archive_type, period_start, period_end, path, rows, bytes, checksum, status, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		archiveType, periodStart, periodEnd, relPath, rows, bytesN, checksum, 1,
		a.Now().Format("2006-01-02 15:04:05"))
	if err != nil {
		return fmt.Errorf("写归档索引失败：%w", err)
	}
	return nil
}

// archiveCommit 校验归档文件 → 写索引；任一步失败删掉未登记的归档文件
func (a *App) archiveCommit(archiveType, periodStart, periodEnd string, rows int64, res archiveWriteResult) error {
	if err := VerifyArchiveFile(res.Abs); err != nil {
		_ = os.Remove(res.Abs)
		_ = os.Remove(res.Abs + ".sha256")
		return err
	}
	if err := a.insertArchiveIndex(archiveType, periodStart, periodEnd, res.Rel, rows, res.Bytes, res.Checksum); err != nil {
		_ = os.Remove(res.Abs)
		_ = os.Remove(res.Abs + ".sha256")
		return err
	}
	return nil
}

// dayRange 从若干日期（YYYY-MM-DD）取最小/最大拼成 period_start / period_end
func (a *App) dayRange(days []string) (string, string) {
	var valid []string
	for _, d := range days {
		if _, err := time.Parse("2006-01-02", d); err == nil {
			valid = append(valid, d)
		}
	}
	if len(valid) == 0 {
		now := a.Now().Format("2006-01-02")
		return now + " 00:00:00", now + " 23:59:59"
	}
	sort.Strings(valid)
	return valid[0] + " 00:00:00", valid[len(valid)-1] + " 23:59:59"
}

// archiveRequestLogs 归档并删除过期 request_logs；返回生成的归档文件数
func (a *App) archiveRequestLogs(pol LogRetentionPolicy) (int, error) {
	if a.DB == nil || isProtectedTable(RetentionRequestLogs) {
		return 0, errArchiveDBUnavailable
	}
	cutoff := a.Now().AddDate(0, 0, -pol.RequestLogs).Format("2006-01-02 15:04:05")
	created := 0
	for batch := 0; batch < archiveMaxBatches; batch++ {
		rows, err := a.DB.Query(
			"SELECT * FROM request_logs WHERE created_at < ? ORDER BY id LIMIT ?", cutoff, archiveRowBatch)
		if err != nil {
			return created, fmt.Errorf("查询过期请求日志失败：%w", err)
		}
		if len(rows) == 0 {
			break
		}
		periodStart, periodEnd := requestLogPeriod(rows, a.Now())
		res, err := a.writeJSONLArchive(rows)
		if err != nil {
			return created, err
		}
		if err := a.archiveCommit(ArchiveTypeRequestLogs, periodStart, periodEnd, int64(len(rows)), res); err != nil {
			return created, err
		}
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			if id := anyToInt64(row["id"]); id > 0 {
				ids = append(ids, id)
			}
		}
		if err := a.deleteRequestLogIDs(ids, cutoff); err != nil {
			return created, err
		}
		created++
		if len(rows) < archiveRowBatch {
			break
		}
	}
	return created, nil
}

// requestLogPeriod 取这批过期行的最小/最大 created_at 作为归档时间段
func requestLogPeriod(rows []map[string]any, now time.Time) (string, string) {
	var start, end string
	for _, row := range rows {
		ts := strings.TrimSpace(fmt.Sprint(row["created_at"]))
		if ts == "" || ts == "<nil>" {
			continue
		}
		if start == "" || ts < start {
			start = ts
		}
		if end == "" || ts > end {
			end = ts
		}
	}
	if start == "" {
		start = now.Format("2006-01-02 15:04:05")
	}
	if end == "" {
		end = start
	}
	return start, end
}

// deleteRequestLogIDs 按已归档的 id 精确删除（带 cutoff 二次兜底，绝不误删新行）
func (a *App) deleteRequestLogIDs(ids []int64, cutoff string) error {
	if len(ids) == 0 {
		return nil
	}
	for i := 0; i < len(ids); i += archiveDeleteStep {
		end := i + archiveDeleteStep
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[i:end]
		ph := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk)+1)
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, cutoff)
		if _, _, err := a.DB.Exec(
			"DELETE FROM request_logs WHERE id IN ("+ph+") AND created_at < ?", args...); err != nil {
			return fmt.Errorf("删除已归档请求日志失败：%w", err)
		}
	}
	return nil
}

// archivePayloadFiles 归档过期载荷文件（tar.gz），成功后删除原文件
func (a *App) archivePayloadFiles(pol LogRetentionPolicy) (int, error) {
	cutoffDay := a.Now().AddDate(0, 0, -pol.Payload).Format("2006-01-02")
	files := a.payloadFilesBefore(cutoffDay)
	if len(files) == 0 {
		return 0, nil
	}
	days := make([]string, 0, len(files))
	dirs := map[string]bool{}
	for _, f := range files {
		day := filepath.Base(filepath.Dir(f))
		days = append(days, day)
		dirs[filepath.Dir(f)] = true
	}
	start, end := a.dayRange(days)
	res, err := a.writeTarGzArchive(ArchiveTypePayload, files, a.PayloadRoot())
	if err != nil {
		return 0, err
	}
	if err := a.archiveCommit(ArchiveTypePayload, start, end, int64(len(files)), res); err != nil {
		return 0, err
	}
	for _, f := range files {
		_ = os.Remove(f)
	}
	for d := range dirs {
		_ = os.Remove(d)
	}
	return 1, nil
}

// archiveDebugLogs 归档过期 debug.log 轮转文件（不碰当前在写的 debug.log）
func (a *App) archiveDebugLogs(pol LogRetentionPolicy) (int, error) {
	cutoffDay := a.Now().AddDate(0, 0, -pol.DebugLog).Format("2006-01-02")
	files := a.debugLogFilesBefore(cutoffDay)
	if len(files) == 0 {
		return 0, nil
	}
	loc := a.locOrUTC()
	days := make([]string, 0, len(files))
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			days = append(days, info.ModTime().In(loc).Format("2006-01-02"))
		}
	}
	start, end := a.dayRange(days)
	res, err := a.writeTarGzArchive(ArchiveTypeDebugLog, files, a.Cfg.RuntimeDir)
	if err != nil {
		return 0, err
	}
	if err := a.archiveCommit(ArchiveTypeDebugLog, start, end, int64(len(files)), res); err != nil {
		return 0, err
	}
	for _, f := range files {
		_ = os.Remove(f)
	}
	return 1, nil
}

// archiveStructuredLogs 归档过期结构化日志（<RuntimeDir>/logs/app-YYYY-MM-DD.log）
func (a *App) archiveStructuredLogs(pol LogRetentionPolicy) (int, error) {
	cutoffDay := a.Now().AddDate(0, 0, -pol.StructuredLog).Format("2006-01-02")
	files := a.structuredLogFilesBefore(cutoffDay)
	if len(files) == 0 {
		return 0, nil
	}
	days := make([]string, 0, len(files))
	for _, f := range files {
		name := filepath.Base(f)
		days = append(days, strings.TrimSuffix(strings.TrimPrefix(name, "app-"), ".log"))
	}
	start, end := a.dayRange(days)
	res, err := a.writeTarGzArchive(ArchiveTypeStructuredLog, files, a.structuredLogDir())
	if err != nil {
		return 0, err
	}
	if err := a.archiveCommit(ArchiveTypeStructuredLog, start, end, int64(len(files)), res); err != nil {
		return 0, err
	}
	for _, f := range files {
		_ = os.Remove(f)
	}
	return 1, nil
}

// ArchiveLogsNow 立即执行一轮日志归档（供测试与手动触发）；返回生成的归档文件数
//
// 表不存在 / DB 不可用：不 panic，记一次日志并返回错误；已成功归档的类型不受影响。
func (a *App) ArchiveLogsNow() (created int, err error) {
	pol := a.LogRetentionPolicy()
	n, e := a.archiveRequestLogs(pol)
	created += n
	if e != nil {
		log.Printf("归档请求日志失败：%v", e)
		err = e
	}
	if a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return created, err
	}
	steps := []struct {
		name string
		fn   func(LogRetentionPolicy) (int, error)
	}{
		{ArchiveTypePayload, a.archivePayloadFiles},
		{ArchiveTypeDebugLog, a.archiveDebugLogs},
		{ArchiveTypeStructuredLog, a.archiveStructuredLogs},
	}
	for _, st := range steps {
		n, e := st.fn(pol)
		created += n
		if e != nil {
			log.Printf("归档 %s 失败：%v", st.name, e)
			if err == nil {
				err = e
			}
		}
	}
	return created, err
}

// maybeArchiveLogs 每日一次日志归档（受 settings log_archive_enabled 控制，默认关闭）
//
// 成功后才写当日标记；失败不写标记，下一轮巡检会重试。
func (s *Scheduler) maybeArchiveLogs() {
	if !s.app.ArchiveEnabled() {
		return
	}
	today := s.app.Now().Format("2006-01-02")
	if s.app.Redis != nil {
		if v, err := s.app.Redis.Get(logArchiveMarkKey); err == nil && v == today {
			return // 今天已归档过
		}
	}
	n, err := s.app.ArchiveLogsNow()
	if err != nil {
		return // ArchiveLogsNow 已记日志；不写标记以便重试
	}
	if s.app.Redis != nil {
		s.app.Redis.SetEX(logArchiveMarkKey, 25*3600, today)
	}
	if n > 0 {
		log.Printf("日志归档完成：生成 %d 个归档文件", n)
	}
}
