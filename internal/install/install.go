// 全新安装的执行流程：建库 → 建表 → 初始化管理员 → 写安装标记。
//
// 幂等性：全程不 DROP、不覆盖已有数据。重复执行只会补缺失的表与缺失的管理员。
package install

import (
	"aiapigo/internal/app"
	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
	"aiapigo/internal/password"
	"fmt"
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
