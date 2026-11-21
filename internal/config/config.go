// Package config 读取并承载站点配置。
//
// 与 PHP 侧的 common/config.php 对齐：同一份 config.php（PHP 数组）由 Go 解析，
// 保证切换目录后不需要改配置、不需要迁移数据。
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Config 全站配置
type Config struct {
	// Fingerprint 启动时 config.php 的内容指纹（sha256 前 12 位）。
	//
	// 为什么需要它：Load 用 sync.Once 只读一次文件，运行期改 config.php
	// 不会生效——曾因此出现「服务连错了库，登录一直报密码错误」的故障，
	// 改回配置后仍不生效，排查很久。有了指纹，运行期就能比对
	// 「磁盘上的配置」与「进程实际使用的配置」是否一致（见 /healthz 的 config_stale）。
	Fingerprint string

	DB struct {
		Host    string
		Port    int
		Name    string
		User    string
		Pass    string
		Charset string
	}
	Redis struct {
		Host   string
		Port   int
		Prefix string
	}
	GeminiCLI struct {
		ClientID     string
		ClientSecret string
	}
	Limits struct {
		SourceMinute int
	}
	Proxy struct {
		Type string
		Host string
		Port int
		User string
		Pass string
	}
	Timezone string
	Version  string
	Debug    bool

	// Root 站点根目录：只用来读 PHP 侧的 common/config.php、.keys/ 与托管静态资源。
	// 它指向的是「要接管的那套站点数据」，不是本项目代码目录。
	Root string

	// RuntimeDir 本项目自己的运行期目录（锁文件、标记文件、日志）。
	//
	// 刻意与 Root 解耦：PHP 侧同样有 runtime/ 且由 PHP 进程读写，
	// 两边共用会让锁互相不可见（重复执行）或权限打架（PHP 建的 root 属主文件
	// Go 的 www 身份写不进去）。Go 独占自己的目录，不需要任何共享。
	RuntimeDir string
}

var (
	once   sync.Once
	cached *Config
	errVal error
)

// Load 加载配置（单次）
func Load(root string) (*Config, error) {
	once.Do(func() {
		cached, errVal = load(root)
	})
	return cached, errVal
}

// ConfigFilePath 站点配置文件路径（与 PHP 侧同一份）
func ConfigFilePath(root string) string { return root + "/common/config.php" }

// FileFingerprint 计算配置文件当前内容的指纹；文件读不到时返回空串。
//
// 运行期用它和 Config.Fingerprint 比对：不一致说明 config.php 在进程启动后
// 被改过，进程仍在用旧配置（sync.Once 不会重读），需要重启才生效。
func FileFingerprint(root string) string {
	data, err := os.ReadFile(ConfigFilePath(root))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:12]
}

// defaultRuntimeDir 推导本项目自己的运行期目录。
//
// 约定：可执行文件所在目录下的 runtime/（即 <项目>/runtime）。
// 二进制通常在 <项目>/bin/aiapigo，所以取「二进制目录的上一层」；
// 若二进制直接放在项目根，则用其所在目录本身。
//
// 不用 -root 推导是刻意的：那会把 Go 的运行期文件又写回 PHP 站点目录，
// 两边锁互不可见、还会撞上权限（PHP 用 root 建的文件 www 写不进去）。
func defaultRuntimeDir() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "runtime" // 退化：工作目录下的 runtime
	}
	dir := filepath.Dir(exe)
	// 二进制在 bin/ 下 → 项目根是上一层
	if filepath.Base(dir) == "bin" && filepath.Base(filepath.Dir(dir)) != "/" {
		dir = filepath.Dir(dir)
	}
	return filepath.Join(dir, "runtime")
}

func load(root string) (*Config, error) {
	path := ConfigFilePath(root)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: cannot read %s: %w", path, err)
	}
	c := &Config{Root: root, RuntimeDir: defaultRuntimeDir()}
	sum := sha256.Sum256(data)
	c.Fingerprint = hex.EncodeToString(sum[:])[:12]
	body := string(data)

	// 逐段解析 PHP 数组：用正则抽取 'key' => 'value' / 'key' => 数字
	// 这里刻意不做通用 PHP 解析（复杂度高），只解析 config.php 这几种固定形态。
	section := func(name string) string {
		// 找 'name' => [ ... ] 或 'name' => array ( ... )
		idx := strings.Index(body, "'"+name+"'")
		if idx < 0 {
			return ""
		}
		rest := body[idx:]
		open := strings.Index(rest, "(")
		if open < 0 {
			return ""
		}
		depth := 0
		for i := open; i < len(rest); i++ {
			switch rest[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					return rest[open : i+1]
				}
			}
		}
		return ""
	}

	get := func(sec, key string) string {
		return phpStringValue(sec, key)
	}

	if s := section("db"); s != "" {
		c.DB.Host = get(s, "host")
		c.DB.Port = atoi(get(s, "port"), 3306)
		c.DB.Name = get(s, "name")
		c.DB.User = get(s, "user")
		c.DB.Pass = get(s, "pass")
		c.DB.Charset = get(s, "charset")
	}
	if s := section("redis"); s != "" {
		c.Redis.Host = get(s, "host")
		c.Redis.Port = atoi(get(s, "port"), 6379)
		c.Redis.Prefix = get(s, "prefix")
	}
	if s := section("gemini_cli"); s != "" {
		c.GeminiCLI.ClientID = get(s, "client_id")
		c.GeminiCLI.ClientSecret = get(s, "client_secret")
	}
	if s := section("limits"); s != "" {
		c.Limits.SourceMinute = atoi(get(s, "source_minute"), 60)
	}
	if s := section("proxy"); s != "" {
		c.Proxy.Type = get(s, "type")
		c.Proxy.Host = get(s, "host")
		c.Proxy.Port = atoi(get(s, "port"), 0)
		c.Proxy.User = get(s, "user")
		c.Proxy.Pass = get(s, "pass")
	}
	c.Timezone = phpScalar(body, "timezone")
	c.Version = phpScalar(body, "version")
	c.Debug = phpScalar(body, "debug") == "true" || phpScalar(body, "debug") == "1"

	if c.DB.Host == "" || c.DB.Name == "" {
		return nil, errors.New("config: db section incomplete in config.php")
	}
	if c.Timezone == "" {
		c.Timezone = "Asia/Shanghai"
	}
	if c.Redis.Host == "" {
		c.Redis.Host = "127.0.0.1"
	}
	if c.Redis.Port == 0 {
		c.Redis.Port = 6379
	}
	return c, nil
}

// phpStringValue 从 PHP 数组片段中取 key 对应的字符串/数字值
func phpStringValue(sec, key string) string {
	needle := "'" + key + "'"
	idx := strings.Index(sec, needle)
	if idx < 0 {
		return ""
	}
	rest := sec[idx+len(needle):]
	arrow := strings.Index(rest, "=>")
	if arrow < 0 {
		return ""
	}
	rest = strings.TrimSpace(rest[arrow+2:])
	if rest == "" {
		return ""
	}
	if rest[0] == '\'' || rest[0] == '"' {
		q := rest[0]
		end := 1
		for end < len(rest) {
			if rest[end] == '\\' {
				end += 2
				continue
			}
			if rest[end] == q {
				break
			}
			end++
		}
		if end >= len(rest) {
			return ""
		}
		return unescapePHP(rest[1:end])
	}
	// 数字或 true/false
	end := 0
	for end < len(rest) && (rest[end] == '-' || rest[end] == '.' || (rest[end] >= '0' && rest[end] <= '9')) {
		end++
	}
	if end > 0 {
		return rest[:end]
	}
	for end < len(rest) && rest[end] != ',' && rest[end] != ')' && rest[end] != '\n' {
		end++
	}
	return strings.TrimSpace(rest[:end])
}

// phpScalar 取顶层的 key => value
func phpScalar(body, key string) string {
	return phpStringValue(body, key)
}

func unescapePHP(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case '\\':
				sb.WriteByte('\\')
			case '\'':
				sb.WriteByte('\'')
			case '"':
				sb.WriteByte('"')
			default:
				sb.WriteByte(s[i])
			}
			continue
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

func atoi(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return v
}
