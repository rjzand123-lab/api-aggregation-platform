// 阶段 8 T8.16：日志归档（gzip JSONL / tar.gz / 校验和 / 索引 / 删除门控）测试。
package app

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/config"
)

// newArchiveTestApp 构造仅含临时运行目录的最小 App（不连 DB）。
func newArchiveTestApp(t *testing.T, root string) *App {
	t.Helper()
	return &App{
		Cfg: &config.Config{RuntimeDir: root},
		l1:  newTTLCache(),
		loc: time.UTC,
	}
}

// readGzipLines 解压 gzip 归档并返回按行切分的 JSON 对象。
func readGzipLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("打开归档失败：%v", err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip 打开失败：%v", err)
	}
	defer zr.Close()
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip 读取失败：%v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("归档行不是合法 JSON：%v (%s)", err, line)
		}
		out = append(out, m)
	}
	return out
}

// TestArchiveJSONLGzipAndChecksum 归档写入后可解压读回；校验和正确；篡改或损坏 gzip 校验失败。
func TestArchiveJSONLGzipAndChecksum(t *testing.T) {
	root := t.TempDir()
	a := newArchiveTestApp(t, root)
	rows := []map[string]any{
		{"id": int64(1), "model": "gpt-4o", "created_at": "2020-01-01 00:00:00"},
		{"id": int64(2), "model": "gpt-4o-mini", "created_at": "2020-01-02 00:00:00"},
	}
	res, err := a.writeJSONLArchive(rows)
	if err != nil {
		t.Fatalf("写归档失败：%v", err)
	}
	if res.Rel == "" || !strings.HasPrefix(res.Rel, DefaultLogArchiveDir+"/") {
		t.Fatalf("归档相对路径错误：%q", res.Rel)
	}
	if res.Bytes <= 0 || len(res.Checksum) != 64 {
		t.Fatalf("归档元信息错误：bytes=%d checksum=%q", res.Bytes, res.Checksum)
	}
	if err := VerifyArchiveFile(res.Abs); err != nil {
		t.Fatalf("正常归档校验应通过：%v", err)
	}
	got := readGzipLines(t, res.Abs)
	if len(got) != len(rows) {
		t.Fatalf("归档行数错误：got %d want %d", len(got), len(rows))
	}
	if got[1]["model"] != "gpt-4o-mini" {
		t.Fatalf("归档内容错误：%v", got[1])
	}

	// 篡改归档内容：校验和必须失败
	data, err := os.ReadFile(res.Abs)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(res.Abs, append(data, 'x'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyArchiveFile(res.Abs); err == nil {
		t.Fatal("篡改归档后校验应失败")
	}

	// 校验和正确但内容不是 gzip：gzip 校验失败
	bad := filepath.Join(root, "bad.tar.gz")
	if err := os.WriteFile(bad, []byte("not a gzip stream"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte("not a gzip stream"))
	if err := os.WriteFile(bad+".sha256", []byte(hex.EncodeToString(h[:])+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyArchiveFile(bad); err == nil {
		t.Fatal("非 gzip 文件校验应失败")
	}

	// 缺校验文件：失败
	if err := os.Remove(bad + ".sha256"); err != nil {
		t.Fatal(err)
	}
	if err := VerifyArchiveFile(bad); err == nil {
		t.Fatal("缺校验文件应失败")
	}
}

// TestArchiveTarGzReadable tar.gz 归档可完整解压且条目名保持相对路径。
func TestArchiveTarGzReadable(t *testing.T) {
	root := t.TempDir()
	a := newArchiveTestApp(t, root)
	base := filepath.Join(root, "logs", "payload", "2000-01-01")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(base, "a.json.gz")
	if err := os.WriteFile(f1, []byte("payload-a"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := a.writeTarGzArchive(ArchiveTypePayload, []string{f1}, filepath.Join(root, "logs", "payload"))
	if err != nil {
		t.Fatalf("写 tar.gz 失败：%v", err)
	}
	if err := VerifyArchiveFile(res.Abs); err != nil {
		t.Fatalf("tar.gz 校验失败：%v", err)
	}
	f, err := os.Open(res.Abs)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	hdr, err := tr.Next()
	if err != nil {
		t.Fatalf("读取 tar 条目失败：%v", err)
	}
	if hdr.Name != "2000-01-01/a.json.gz" {
		t.Fatalf("tar 条目名错误：%q", hdr.Name)
	}
	body, _ := io.ReadAll(tr)
	if string(body) != "payload-a" {
		t.Fatalf("tar 条目内容错误：%q", string(body))
	}
}

// TestArchiveLogsNowNoDB DB 不可用时不 panic，返回错误且不删任何文件。
func TestArchiveLogsNowNoDB(t *testing.T) {
	root := t.TempDir()
	a := newArchiveTestApp(t, root)
	n, err := a.ArchiveLogsNow()
	if err == nil {
		t.Fatal("DB 不可用时应返回错误")
	}
	if n != 0 {
		t.Fatalf("DB 不可用不应生成归档：%d", n)
	}
}

// ensureArchiveIndexTable 确保 log_archive_index 存在（与 p8 §3.4 DDL 一致，幂等）。
func ensureArchiveIndexTable(t *testing.T, a *App) bool {
	t.Helper()
	if a.DB == nil {
		return false
	}
	ddl := "CREATE TABLE IF NOT EXISTS `log_archive_index` (" +
		"`id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"`archive_type` varchar(32) NOT NULL," +
		"`period_start` datetime NOT NULL," +
		"`period_end` datetime NOT NULL," +
		"`path` varchar(255) NOT NULL," +
		"`rows` bigint(20) NOT NULL DEFAULT '0'," +
		"`bytes` bigint(20) NOT NULL DEFAULT '0'," +
		"`checksum` varchar(64) NOT NULL DEFAULT ''," +
		"`status` tinyint(4) NOT NULL DEFAULT '1'," +
		"`created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"PRIMARY KEY (`id`)," +
		"KEY `idx_type_period` (`archive_type`,`period_start`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci"
	if _, _, err := a.DB.Exec(ddl); err != nil {
		return false
	}
	return true
}

// TestArchivePayloadWithMySQL 真实 MySQL：载荷归档成功写索引并删除原文件。
func TestArchivePayloadWithMySQL(t *testing.T) {
	pool := openLocalTestDB(t)
	if pool == nil {
		t.Skip("本机 MySQL 不可用，跳过")
	}
	root := t.TempDir()
	a := newArchiveTestApp(t, root)
	a.DB = pool
	if !ensureArchiveIndexTable(t, a) {
		t.Skip("log_archive_index 不可用，跳过")
	}
	a.l1.set("setting:"+SettingLogRetentionDays, `{"payload":1}`, time.Minute)
	day := a.Now().AddDate(0, 0, -30).Format("2006-01-02")
	dir := filepath.Join(a.PayloadRoot(), day)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "p.json.gz")
	if err := os.WriteFile(src, []byte("payload-content"), 0o600); err != nil {
		t.Fatal(err)
	}

	n, err := a.archivePayloadFiles(a.LogRetentionPolicy())
	if err != nil {
		t.Fatalf("归档载荷失败：%v", err)
	}
	if n != 1 {
		t.Fatalf("应生成 1 个归档文件，got %d", n)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("归档成功后原载荷文件应被删除：%v", err)
	}
	row, err := pool.QueryRow(
		"SELECT id, path, rows, bytes, checksum, status FROM log_archive_index WHERE archive_type = ? ORDER BY id DESC LIMIT 1",
		ArchiveTypePayload)
	if err != nil {
		t.Fatalf("读取归档索引失败：%v", err)
	}
	defer func() {
		_, _, _ = pool.Exec("DELETE FROM log_archive_index WHERE id = ?", anyToInt64(row["id"]))
	}()
	if anyToInt64(row["status"]) != 1 || anyToInt64(row["rows"]) != 1 || anyToInt64(row["bytes"]) <= 0 {
		t.Fatalf("归档索引字段错误：%v", row)
	}
	rel, _ := row["path"].(string)
	if !strings.HasPrefix(rel, DefaultLogArchiveDir+"/") {
		t.Fatalf("归档索引 path 应为相对 RuntimeDir：%q", rel)
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := VerifyArchiveFile(abs); err != nil {
		t.Fatalf("索引指向的归档文件校验失败：%v", err)
	}
	if sum, _ := row["checksum"].(string); sum == "" {
		t.Fatal("归档索引 checksum 为空")
	}
}

// TestArchiveDeleteGatedByCutoffWithMySQL 真实 MySQL：按 id+cutoff 删除，只删已归档的旧行。
func TestArchiveDeleteGatedByCutoffWithMySQL(t *testing.T) {
	pool := openLocalTestDB(t)
	if pool == nil {
		t.Skip("本机 MySQL 不可用，跳过")
	}
	a := newArchiveTestApp(t, t.TempDir())
	a.DB = pool
	// 注意：mydb 的 Exec 不回传自增 ID（lastID 不可信），改用唯一 marker 回查。
	marker := "__p86_archive_test_" + randomHex(8) + "__"
	if _, _, err := pool.Exec(
		"INSERT INTO request_logs (model, created_at) VALUES (?, '2000-01-01 00:00:00')", marker); err != nil {
		t.Skipf("request_logs 不可写（表结构未迁移？），跳过：%v", err)
	}
	if _, _, err := pool.Exec(
		"INSERT INTO request_logs (model, created_at) VALUES (?, ?)",
		marker, a.Now().Format("2006-01-02 15:04:05")); err != nil {
		_, _, _ = pool.Exec("DELETE FROM request_logs WHERE model = ?", marker)
		t.Fatalf("插入新行失败：%v", err)
	}
	defer func() {
		_, _, _ = pool.Exec("DELETE FROM request_logs WHERE model = ?", marker)
	}()
	rows, err := pool.Query("SELECT id, created_at FROM request_logs WHERE model = ? ORDER BY created_at", marker)
	if err != nil || len(rows) != 2 {
		t.Fatalf("回查测试行失败：rows=%v err=%v", rows, err)
	}
	oldID := anyToInt64(rows[0]["id"])
	newID := anyToInt64(rows[1]["id"])
	if oldID <= 0 || newID <= 0 || oldID == newID {
		t.Fatalf("测试行 id 异常：old=%d new=%d", oldID, newID)
	}
	cutoff := a.Now().AddDate(0, 0, -7).Format("2006-01-02 15:04:05")
	if err := a.deleteRequestLogIDs([]int64{oldID, newID}, cutoff); err != nil {
		t.Fatalf("按 id 删除失败：%v", err)
	}
	if _, err := pool.QueryRow("SELECT id FROM request_logs WHERE id = ?", oldID); err == nil {
		t.Fatal("已归档旧行应被删除")
	}
	if _, err := pool.QueryRow("SELECT id FROM request_logs WHERE id = ?", newID); err != nil {
		t.Fatal("未过期新行不应被删除（cutoff 兜底失效）")
	}
}
