// 安装状态检测与环境检查。
// 详细决策记录已移入知识库与提交说明。
package install

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// 安装锁文件名。放在 install/ 下，该目录已被静态托管屏蔽（返回 404）。
const lockFile = ".installed"

// 历史 PHP 的迁移标记，与安装锁是两回事：
// .migrated 表示「库结构迁移到第 N 步」，.installed 表示「安装向导已完成」。
const migratedFile = ".migrated"

// Status 安装状态
type Status struct {
	Installed bool   // 安装锁存在
	LockPath  string // 安装锁路径
	// ConfigExists 配置文件是否已存在（已安装但配置被删 = 需要修复）
	ConfigExists bool
	ConfigPath   string
	// MigrationMarked 历史迁移标记是否存在（从 PHP 站迁移过来的库会有）
	MigrationMarked bool
}

// Detect 检测安装状态
// 详细决策记录已移入知识库与提交说明。
func Detect(root string) Status {
	// 新载体优先，回退旧载体（与 config.ConfigFilePath 的选择顺序一致）
	jsonPath := filepath.Join(root, "common", "config.json")
	phpPath := filepath.Join(root, "common", "config.php")
	cfgPath := jsonPath
	if _, err := os.Stat(jsonPath); err != nil {
		if _, err := os.Stat(phpPath); err == nil {
			cfgPath = phpPath
		}
	}
	st := Status{
		LockPath:   filepath.Join(root, "install", lockFile),
		ConfigPath: cfgPath,
	}
	if _, err := os.Stat(cfgPath); err == nil {
		st.ConfigExists = true
	}
	lockExists := false
	if _, err := os.Stat(st.LockPath); err == nil {
		lockExists = true
	}
	// 配置存在即视为已安装（兼容 PHP 时代部署的站点）
	st.Installed = lockExists || st.ConfigExists
	if b, err := os.ReadFile(filepath.Join(root, "install", migratedFile)); err == nil && len(b) > 0 {
		st.MigrationMarked = true
	}
	return st
}

// WriteLock 写安装锁。内容为安装时间与版本，便于日后排查「哪次装的」。
func WriteLock(root, version string) error {
	dir := filepath.Join(root, "install")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 install 目录失败：%w", err)
	}
	body := fmt.Sprintf("installed_at=%s\nversion=%s\n",
		time.Now().Format(time.RFC3339), version)
	if err := os.WriteFile(filepath.Join(dir, lockFile), []byte(body), 0o600); err != nil {
		return fmt.Errorf("写入安装锁失败：%w", err)
	}
	return nil
}

// CheckItem 单项环境检查结果
type CheckItem struct {
	Name string // 检查项名称
	OK   bool
	// Detail 失败原因或补充说明
	Detail string
	// Required 是否必须通过（否则不能继续安装）
	Required bool
}

// CheckEnv 环境检查。
// 详细决策记录已移入知识库与提交说明。
func CheckEnv(root string, db DBParams, skipDB bool) []CheckItem {
	items := []CheckItem{
		checkWritable("站点根目录可写", root),
		checkWritable("install 目录可写", filepath.Join(root, "install")),
		checkWritable("common 目录可写", filepath.Join(root, "common")),
		checkEncKey(root),
	}
	if skipDB {
		// 用户还没填数据库信息：不探测，避免把「没填」误报成「连不上」
		items = append(items, CheckItem{
			Name: "MySQL 连接", Required: true,
			Detail: "待填写数据库信息后检查",
		})
		return items
	}
	items = append(items, checkMySQL(db))
	items = append(items, checkRedis(db))
	return items
}

// checkWritable 目录是否存在且可写（不存在时尝试创建）
func checkWritable(name, dir string) CheckItem {
	it := CheckItem{Name: name, Required: true}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		it.Detail = "目录不存在且无法创建：" + err.Error()
		return it
	}
	// 用临时文件实测可写，比只看权限位可靠（还要考虑 ACL、只读挂载等）
	f := filepath.Join(dir, ".write_test")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		it.Detail = "目录不可写：" + err.Error()
		return it
	}
	_ = os.Remove(f)
	it.OK = true
	return it
}

// checkEncKey 加密密钥是否可用（缺失时安装阶段生成）
func checkEncKey(root string) CheckItem {
	it := CheckItem{Name: "字段加密密钥（.keys/enc.key）", Required: true}
	p := filepath.Join(root, ".keys", "enc.key")
	if b, err := os.ReadFile(p); err == nil && len(b) >= 32 {
		it.OK = true
		it.Detail = "已存在"
		return it
	}
	// 缺失时由安装器生成（见 EnsureEncKey）
	if err := EnsureEncKey(root); err != nil {
		it.Detail = "缺失且生成失败：" + err.Error()
		return it
	}
	it.OK = true
	it.Detail = "已自动生成"
	return it
}

// checkMySQL 数据库连通性（先连不带库名的连接，因为库可能还不存在）
func checkMySQL(db DBParams) CheckItem {
	it := CheckItem{Name: "MySQL 连接", Required: true}
	err := pingServer(db)
	if err != nil {
		it.Detail = err.Error()
		return it
	}
	it.OK = true
	return it
}

// ---- 合并自 env_part2.go ----

// 本文件由 env.go 按职责拆分而来（原文件超 200 行硬上限）。

// checkRedis Redis 连通性（可选：不可用时网关降级为纯 DB 缓存）
func checkRedis(db DBParams) CheckItem {
	it := CheckItem{Name: "Redis 连接（可选，不可用则降级）", Required: false}
	if db.RedisHost == "" {
		it.Detail = "未配置，将不启用 Redis 缓存"
		return it
	}
	addr := net.JoinHostPort(db.RedisHost, strconv.Itoa(db.RedisPort))
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		it.Detail = "连接失败：" + err.Error()
		return it
	}
	_ = c.Close()
	it.OK = true
	return it
}
