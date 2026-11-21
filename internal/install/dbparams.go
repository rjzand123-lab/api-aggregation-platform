// 数据库参数、临时连接建库、正式配置生成。
//
// 「临时连接」的含义：建库时数据库还不存在，不能用最终配置去连。
// 所以先只带 host/port/user/pass 连上去执行 CREATE DATABASE，
// 建好之后再切到带库名的连接建表。
package install

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// DBParams 安装向导收集的数据库参数
type DBParams struct {
	Host string
	Port int
	Name string // 库名
	User string
	Pass string

	// Redis 相关（可选）
	RedisHost   string
	RedisPort   int
	RedisPrefix string
}

// DefaultDBParams 默认值（与常见宝塔环境一致）
func DefaultDBParams() DBParams {
	return DBParams{
		Host:        "localhost",
		Port:        3306,
		RedisHost:   "127.0.0.1",
		RedisPort:   6379,
		RedisPrefix: "aiapi:",
	}
}

// Normalize 补默认值并做基本校验
func (p *DBParams) Normalize() error {
	p.Host = strings.TrimSpace(p.Host)
	p.Name = strings.TrimSpace(p.Name)
	p.User = strings.TrimSpace(p.User)
	p.RedisHost = strings.TrimSpace(p.RedisHost)
	p.RedisPrefix = strings.TrimSpace(p.RedisPrefix)

	if p.Host == "" {
		p.Host = "localhost"
	}
	if p.Port <= 0 {
		p.Port = 3306
	}
	if p.RedisPort <= 0 {
		p.RedisPort = 6379
	}
	if p.RedisPrefix == "" {
		p.RedisPrefix = "aiapi:"
	}
	if p.Name == "" {
		return errors.New("数据库名不能为空")
	}
	if p.User == "" {
		return errors.New("数据库用户名不能为空")
	}
	// 库名会被拼进 CREATE DATABASE 语句，必须白名单校验
	if !validIdent(p.Name) {
		return fmt.Errorf("数据库名 %q 含非法字符（只允许字母、数字、下划线）", p.Name)
	}
	if p.Port < 1 || p.Port > 65535 {
		return fmt.Errorf("端口 %d 非法", p.Port)
	}
	return nil
}

// connConfig 构造 mydb 连接参数；withDB=false 时不带库名（用于建库前探测）
func (p DBParams) connConfig(withDB bool) mydb.Config {
	c := mydb.Config{
		Host:    p.Host,
		Port:    p.Port,
		User:    p.User,
		Pass:    p.Pass,
		Charset: 45, // utf8mb4_general_ci
	}
	if withDB {
		c.DBName = p.Name
	}
	return c
}

// pingServer 用不带库名的临时连接测试 MySQL 是否可达、账号是否有效
func pingServer(p DBParams) error {
	pool := mydb.Open(p.connConfig(false))
	defer pool.Close()
	if _, err := pool.Query("SELECT 1"); err != nil {
		return fmt.Errorf("无法连接 MySQL（%s:%d，用户 %s）：%w", p.Host, p.Port, p.User, err)
	}
	return nil
}

// DatabaseExists 库是否已存在
func DatabaseExists(p DBParams) (bool, error) {
	pool := mydb.Open(p.connConfig(false))
	defer pool.Close()
	rows, err := pool.Query(
		"SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?", p.Name)
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// CreateDatabase 用临时连接建库。已存在则跳过（不报错，便于重复安装）。
func CreateDatabase(p DBParams) (created bool, err error) {
	exists, err := DatabaseExists(p)
	if err != nil {
		return false, fmt.Errorf("检测数据库是否存在失败：%w", err)
	}
	if exists {
		return false, nil
	}
	pool := mydb.Open(p.connConfig(false))
	defer pool.Close()
	// 库名已过 validIdent 白名单，此处拼串安全
	sql := fmt.Sprintf(
		"CREATE DATABASE `%s` DEFAULT CHARSET utf8mb4 COLLATE utf8mb4_unicode_ci", p.Name)
	if _, _, err := pool.Exec(sql); err != nil {
		return false, fmt.Errorf("创建数据库 %s 失败（请确认账号有 CREATE 权限）：%w", p.Name, err)
	}
	return true, nil
}

// EnsureEncKey 确保 .keys/enc.key 存在（缺失时生成 32 字节随机密钥）。
//
// 该密钥用于上游凭据的 AES-256-GCM 加解密。**丢失会导致已存密文无法解密**，
// 所以只在文件不存在时生成，绝不覆盖。
func EnsureEncKey(root string) error {
	dir := filepath.Join(root, ".keys")
	p := filepath.Join(dir, "enc.key")
	if b, err := os.ReadFile(p); err == nil && len(b) >= 32 {
		return nil // 已存在，不覆盖
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建 .keys 目录失败：%w", err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("生成随机密钥失败：%w", err)
	}
	// 权限 600：仅属主可读写
	if err := os.WriteFile(p, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return fmt.Errorf("写入加密密钥失败：%w", err)
	}
	return nil
}

// WriteConfig 生成正式配置文件 common/config.json。
//
// 为什么改成 JSON：这是本项目最后一块 PHP 语法依赖。旧载体是 PHP 数组字面量，
// 只有懂 PHP 的人能手工编辑，也让「纯 Go 项目」这个定位始终名不副实。
// JSON 是标准格式，任何语言、任何编辑器都能读写，不再需要 PHP 语法知识。
//
// 兼容：config.Load 仍能读旧的 config.php（老部署升级不会挂），
// 但**新装一律生成 JSON**，且 JSON 存在时优先于 PHP。
//
// 已存在的文件（JSON 或 PHP）都会先备份，避免误覆盖丢配置。
func WriteConfig(root string, p DBParams, timezone, version string) (string, error) {
	dir := filepath.Join(root, "common")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建 common 目录失败：%w", err)
	}
	path := filepath.Join(dir, "config.json")

	// 备份已有配置（JSON 与旧 PHP 载体都备份，防止升级时丢配置）
	for _, old := range []string{path, filepath.Join(dir, "config.php")} {
		if _, err := os.Stat(old); err != nil {
			continue
		}
		bak := old + ".bak-" + timeStamp()
		if b, rerr := os.ReadFile(old); rerr == nil {
			if werr := os.WriteFile(bak, b, 0o600); werr != nil {
				return "", fmt.Errorf("备份原配置失败：%w", werr)
			}
		}
	}

	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	if version == "" {
		version = "1.2.0"
	}

	cfg := &config.Config{
		DB: config.DBConfig{
			Host: p.Host, Port: p.Port, Name: p.Name,
			User: p.User, Pass: p.Pass, Charset: "utf8mb4",
		},
		Redis: config.RedisConfig{
			Host: p.RedisHost, Port: p.RedisPort, Prefix: p.RedisPrefix,
		},
		Limits:   config.LimitsConfig{SourceMinute: 60},
		Proxy:    config.ProxyConfig{Type: "http"},
		Timezone: timezone,
		Version:  version,
	}
	data, err := config.MarshalJSONConfig(cfg)
	if err != nil {
		return "", fmt.Errorf("生成配置内容失败：%w", err)
	}

	// 权限 600：含数据库密码
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("写入配置文件失败：%w", err)
	}
	return path, nil
}

// timeStamp 生成备份用时间戳
func timeStamp() string {
	return strconv.FormatInt(time.Now().Unix(), 10)
}
