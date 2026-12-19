// 全新安装的执行流程：建库 → 建表 → 初始化管理员 → 写安装标记。
//
// 幂等性：全程不 DROP、不覆盖已有数据。重复执行只会补缺失的表与缺失的管理员。
package install

import (
	"aiapigo/internal/app"
	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
	"aiapigo/internal/password"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Result 安装结果摘要
type Result struct {
	DatabaseCreated bool     // 是否新建了数据库
	TablesCreated   []string // 本次新建的表
	TablesExisted   []string // 已存在而跳过的表
	AdminCreated    bool     // 是否新建了管理员账号
	AdminUser       string   // 管理员用户名
	AdminPassword   string   // 管理员初始密码（仅本次返回，落库为哈希）
	MarkerWritten   bool     // 是否写入 install/.migrated
}

// Options 安装参数
type Options struct {
	Root string // 站点根目录

	// AdminUser / AdminPassword 为空时自动生成：
	// 用户名 admin，密码随机 16 位。生成后**必须交付给用户**（库里只存哈希）：
	// CLI 安装写 0600 一次性文件并把路径打进日志（见 WriteInitialPasswordFile），
	// Web 安装向导在响应里一次性返回给操作者。两种方式都不把明文写进长期日志。
	AdminUser     string
	AdminPassword string

	// CreateDatabase 为 true 时，库不存在会自动 CREATE DATABASE。
	CreateDatabase bool

	// Out 进度输出（nil 表示静默）
	Out func(format string, args ...any)
}

// 安装标记内容。与历史 PHP 的 "46" 区分开：Go 安装器写自己的标识，
// 表示「这套结构由 Go 安装器创建」，不代表 PHP 迁移的第 46 步。
const markerVersion = "go-1"

// Run 执行全新安装。
//
// 返回的 Result 里包含自动生成的管理员密码明文——调用方**必须**把它交付给用户
// （CLI：写 0600 一次性文件并只打印路径；Web：在安装响应里一次性返回），
// 否则用户永远无法登录后台（库里只有哈希）。**禁止把明文写进启动日志。**
func Run(cfg *config.Config, opt Options) (*Result, error) {
	p := DBParams{
		Host: cfg.DB.Host,
		Port: cfg.DB.Port,
		Name: cfg.DB.Name,
		User: cfg.DB.User,
		Pass: cfg.DB.Pass,
	}
	return RunWithParams(opt.Root, p, opt)
}

// RunWithParams 用显式数据库参数执行安装（不依赖 config.Config）。
//
// 为什么需要它：Web 安装向导在配置文件**尚未生成**时就要建表，
// 那时没有 config.Config 可用。CLI 的 Run 只是把 Config 转成 DBParams 再调这里。
func RunWithParams(root string, p DBParams, opt Options) (*Result, error) {
	out := opt.Out
	if out == nil {
		out = func(string, ...any) {}
	}
	res := &Result{}

	// 1) 可选：建库（用临时连接，因为库可能还不存在）
	if opt.CreateDatabase {
		created, err := CreateDatabase(p)
		if err != nil {
			return nil, err
		}
		res.DatabaseCreated = created
	}

	// 2) 连库（此时库应已存在）
	pool := mydb.Open(p.connConfig(true))
	defer pool.Close()
	if err := ping(pool); err != nil {
		return nil, fmt.Errorf("连接数据库失败（库 %s）：%w", p.Name, err)
	}

	// 3) 建表
	for _, t := range tableDDL {
		exists, err := tableExists(pool, t.Name)
		if err != nil {
			return nil, fmt.Errorf("检测表 %s 失败：%w", t.Name, err)
		}
		if exists {
			res.TablesExisted = append(res.TablesExisted, t.Name)
			continue
		}
		if _, _, err := pool.Exec(t.SQL); err != nil {
			return nil, fmt.Errorf("建表 %s 失败：%w", t.Name, err)
		}
		res.TablesCreated = append(res.TablesCreated, t.Name)
		out("  建表 %s ✓", t.Name)
	}

	// 4) 初始化管理员（仅当 admins 表为空）
	created, user, plain, err := ensureAdmin(pool, opt, out)
	if err != nil {
		return nil, err
	}
	res.AdminCreated, res.AdminUser, res.AdminPassword = created, user, plain

	// 5) 写迁移标记（仅在本次确实新建了表时，且不覆盖已有非空标记）
	if len(res.TablesCreated) > 0 {
		if err := writeMarker(root); err != nil {
			return nil, err
		}
		res.MarkerWritten = true
	}
	return res, nil
}

// ping 用一次最轻的查询确认连接可用（mydb 未提供 Ping 方法）
func ping(pool *mydb.Pool) error {
	_, err := pool.Query("SELECT 1")
	return err
}

// ensureAdmin 表为空时创建管理员。返回 (是否新建, 用户名, 初始明文密码)。
func ensureAdmin(pool *mydb.Pool, opt Options, out func(string, ...any)) (bool, string, string, error) {
	rows, err := pool.Query("SELECT COUNT(*) AS n FROM admins")
	if err != nil {
		return false, "", "", fmt.Errorf("查询管理员失败：%w", err)
	}
	if len(rows) > 0 && intOfAny(rows[0]["n"]) > 0 {
		return false, "", "", nil // 已有管理员，不覆盖
	}

	user := strings.TrimSpace(opt.AdminUser)
	if user == "" {
		user = "admin"
	}
	plain := opt.AdminPassword
	generated := false
	if plain == "" {
		plain = randomPassword(16)
		generated = true
	}
	// 复用业务侧的密码强度规则，保证安装出来的账号能通过登录校验
	if msg := app.RegisterValidatePassword(plain); msg != "" {
		return false, "", "", fmt.Errorf("管理员密码不合要求：%s", msg)
	}
	hash, err := password.HashArgon2id(plain)
	if err != nil {
		return false, "", "", fmt.Errorf("密码哈希失败：%w", err)
	}
	if _, _, err := pool.Exec(
		"INSERT INTO admins (username, pass_hash, enabled) VALUES (?, ?, 1)", user, hash); err != nil {
		return false, "", "", fmt.Errorf("创建管理员失败：%w", err)
	}
	if generated {
		out("  创建管理员 %s（密码随机生成，见下方提示）✓", user)
	} else {
		out("  创建管理员 %s ✓", user)
	}
	return true, user, plain, nil
}

// ---- 合并自 install_part2.go ----

// 本文件由 install.go 按职责拆分而来（原文件超 200 行硬上限）。

// writeMarker 写入 install/.migrated。
//
// 已有非空标记时不覆盖：生产库的标记是 PHP 迁移版本号（如 "46"），
// 覆盖它会丢失「该库经历过哪些迁移」的信息。只有全新库（标记不存在或为空）才写。
func writeMarker(root string) error {
	dir := filepath.Join(root, "install")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 install 目录失败：%w", err)
	}
	p := filepath.Join(dir, ".migrated")
	if b, err := os.ReadFile(p); err == nil && strings.TrimSpace(string(b)) != "" {
		return nil // 已有标记，保持原样
	}
	if err := os.WriteFile(p, []byte(markerVersion), 0o644); err != nil {
		return fmt.Errorf("写入安装标记失败：%w", err)
	}
	return nil
}

// WriteInitialPasswordFile 把安装生成的管理员初始密码写入站点内 600 权限的
// 详细决策记录已移入知识库与提交说明。
func WriteInitialPasswordFile(root, password string) (string, error) {
	dir := filepath.Join(root, "install")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建 install 目录失败：%w", err)
	}
	p := filepath.Join(dir, ".admin_initial_password")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(password+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("写入初始密码文件失败：%w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("设置初始密码文件权限失败：%w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("落盘初始密码文件失败：%w", err)
	}
	return p, nil
}

// tableExists 用 information_schema 判断表是否存在（不解析 SHOW TABLES 输出）
func tableExists(pool *mydb.Pool, name string) (bool, error) {
	rows, err := pool.Query(
		"SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?", name)
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// validIdent 校验标识符只含字母数字下划线（库名拼进 DDL 前的最后一道防线）
func validIdent(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		ok := r == '_' ||
			(r >= '0' && r <= '9') ||
			(r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z')
		if !ok {
			return false
		}
	}
	return true
}

// randomPassword 生成含大小写字母与数字的随机密码（满足复杂度校验）
func randomPassword(n int) string {
	const upper = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	const lower = "abcdefghijkmnopqrstuvwxyz"
	const digit = "23456789"
	all := upper + lower + digit
	if n < 3 {
		n = 3
	}
	b := make([]byte, n)
	// 先保证三类字符各出现一次，避免随机结果恰好缺某一类而校验失败
	b[0] = upper[randInt(len(upper))]
	b[1] = lower[randInt(len(lower))]
	b[2] = digit[randInt(len(digit))]
	for i := 3; i < n; i++ {
		b[i] = all[randInt(len(all))]
	}
	// 洗牌，避免前三位的字符类别固定
	for i := len(b) - 1; i > 0; i-- {
		j := randInt(i + 1)
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

// randInt 返回 [0, n) 的密码学随机数
func randInt(n int) int {
	if n <= 0 {
		return 0
	}
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// 熵源不可用时退回时间无关的确定性取模不安全，这里直接 panic：
		// 安装阶段生成弱密码比失败更危险。
		panic("crypto/rand 不可用：" + err.Error())
	}
	v := int(buf[0])<<24 | int(buf[1])<<16 | int(buf[2])<<8 | int(buf[3])
	if v < 0 {
		v = -v
	}
	return v % n
}

// intOfAny 取 map 里的整数（mydb 返回的数值可能是 int64 / string / []byte）
func intOfAny(v any) int {
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	case []byte:
		return atoiPrefix(string(x))
	case string:
		return atoiPrefix(x)
	}
	return 0
}

// atoiPrefix 解析字符串前缀里的数字（COUNT(*) 常以字符串形式返回）
func atoiPrefix(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}
