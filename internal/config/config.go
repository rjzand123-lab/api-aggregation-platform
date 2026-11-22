// 配置加载：支持 JSON 与 PHP 数组两种载体
//
// 历史背景：本项目的配置曾由 PHP 站点生成，格式是 PHP 数组字面量。
// Go 从不执行 PHP，只是把其中的字面量当数据结构解析。
//
// 现在的策略：**优先 JSON，PHP 仅作兼容回退**。
//   - 新部署生成 config.json（标准格式，任何语言都能读，不再需要 PHP 语法知识）
//   - 老部署的 config.php 继续可读，不会因为升级而挂掉
//
// 为什么保留 PHP 分支（2026-11-22 决定）：项目已无任何 .php 文件，本站也早已
// 使用 config.json，这段解析器在本站不生效。保留它纯粹是为了「其他环境若还是
// 旧载体，升级后不会启动失败」。代价只是几十行只读解析代码——它不执行 PHP，
// 与读 JSON 无本质区别，因此不影响「纯 Go 项目」的定性。
//
// 两种载体的字段完全等价，解析结果一致（有测试覆盖）。
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// DBConfig 数据库连接
type DBConfig struct {
	Host    string
	Port    int
	Name    string
	User    string
	Pass    string
	Charset string
}

// RedisConfig 缓存连接
type RedisConfig struct {
	Host   string
	Port   int
	Prefix string
}

// GeminiCLIConfig Gemini CLI 反代渠道的 OAuth 凭据
type GeminiCLIConfig struct {
	ClientID     string
	ClientSecret string
}

// LimitsConfig 限流参数
type LimitsConfig struct {
	SourceMinute int
}

// ProxyConfig 出站代理
type ProxyConfig struct {
	Type string
	Host string
	Port int
	User string
	Pass string
}

// Config 站点配置
type Config struct {
	DB       DBConfig
	Redis    RedisConfig
	GeminiCLI GeminiCLIConfig
	Limits   LimitsConfig
	Proxy    ProxyConfig
	Timezone string
	Version  string
	Debug    bool

	// Root 站点根目录：用来读 .keys/ 与托管静态资源。
	Root string

	// RuntimeDir 本项目自己的运行期目录（锁文件、标记文件、日志）。
	//
	// 刻意与 Root 解耦：运行期状态（锁、标记、日志）属于进程而非站点内容，
	// 混在一起会让「站点根放内容」的划分失效，也容易撞上属主权限问题。
	RuntimeDir string

	// Fingerprint 启动时配置文件内容指纹（sha256 前 12 位）。
	//
	// 为什么需要它：Load 用 sync.Once 只读一次文件，运行期改配置不会生效；
	// /healthz 的 config_stale 靠它判断「盘上配置与进程内是否不一致」，
	// 提示用户重启。
	Fingerprint string

	// Source 配置载体的实际来源（"json" / "php"），便于诊断
	Source string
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

// ResetForTest 清空单次缓存（仅测试用）
func ResetForTest() {
	once = sync.Once{}
	cached = nil
	errVal = nil
}

// JSONConfigPath 新版配置文件路径（优先使用）
func JSONConfigPath(root string) string { return root + "/common/config.json" }

// PHPConfigPath 旧版配置文件路径（兼容回退）
func PHPConfigPath(root string) string { return root + "/common/config.php" }

// ConfigFilePath 返回「当前实际生效」的配置文件路径
//
// 存在 config.json 就用它，否则回退 config.php。
// 两个都不存在时返回 JSON 路径（用于报错文案指向用户应该创建的文件）。
func ConfigFilePath(root string) string {
	if _, err := os.Stat(JSONConfigPath(root)); err == nil {
		return JSONConfigPath(root)
	}
	if _, err := os.Stat(PHPConfigPath(root)); err == nil {
		return PHPConfigPath(root)
	}
	return JSONConfigPath(root)
}

// FileFingerprint 计算配置文件当前内容的指纹；文件读不到时返回空串
func FileFingerprint(root string) string {
	data, err := os.ReadFile(ConfigFilePath(root))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:12]
}

func load(root string) (*Config, error) {
	jsonPath := JSONConfigPath(root)
	phpPath := PHPConfigPath(root)

	c := &Config{Root: root, RuntimeDir: defaultRuntimeDir()}

	// 优先 JSON
	if data, err := os.ReadFile(jsonPath); err == nil {
		sum := sha256.Sum256(data)
		c.Fingerprint = hex.EncodeToString(sum[:])[:12]
		c.Source = "json"
		if err := parseJSONConfig(c, data); err != nil {
			return nil, fmt.Errorf("config: parse %s: %w", jsonPath, err)
		}
		return finalize(c)
	}

	// 回退 PHP（老部署）
	data, err := os.ReadFile(phpPath)
	if err != nil {
		return nil, fmt.Errorf("config: 未找到配置文件（%s 或 %s）: %w", jsonPath, phpPath, err)
	}
	sum := sha256.Sum256(data)
	c.Fingerprint = hex.EncodeToString(sum[:])[:12]
	c.Source = "php"
	parsePHPConfig(c, string(data))
	return finalize(c)
}

// finalize 补齐默认值并校验必填项
func finalize(c *Config) (*Config, error) {
	if c.DB.Host == "" || c.DB.Name == "" {
		return nil, errors.New("config: db section incomplete（需要 db.host 与 db.name）")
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
	if c.DB.Port == 0 {
		c.DB.Port = 3306
	}
	if c.DB.Charset == "" {
		c.DB.Charset = "utf8mb4"
	}
	return c, nil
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

// ---------------------------------------------------------------- JSON 载体

// jsonConfig JSON 配置文件的磁盘结构
//
// 字段名用 snake_case，与旧 PHP 载体保持一致，迁移时逐字段对应、零歧义。
type jsonConfig struct {
	DB struct {
		Host    string `json:"host"`
		Port    int    `json:"port"`
		Name    string `json:"name"`
		User    string `json:"user"`
		Pass    string `json:"pass"`
		Charset string `json:"charset"`
	} `json:"db"`
	Redis struct {
		Host   string `json:"host"`
		Port   int    `json:"port"`
		Prefix string `json:"prefix"`
	} `json:"redis"`
	GeminiCLI struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	} `json:"gemini_cli"`
	Limits struct {
		SourceMinute int `json:"source_minute"`
	} `json:"limits"`
	Proxy struct {
		Type string `json:"type"`
		Host string `json:"host"`
		Port int    `json:"port"`
		User string `json:"user"`
		Pass string `json:"pass"`
	} `json:"proxy"`
	Timezone string `json:"timezone"`
	Version  string `json:"version"`
	Debug    bool   `json:"debug"`
}

// parseJSONConfig 解析 JSON 配置
func parseJSONConfig(c *Config, data []byte) error {
	var j jsonConfig
	if err := json.Unmarshal(data, &j); err != nil {
		return err
	}
	c.DB = DBConfig{
		Host: j.DB.Host, Port: j.DB.Port, Name: j.DB.Name,
		User: j.DB.User, Pass: j.DB.Pass, Charset: j.DB.Charset,
	}
	c.Redis = RedisConfig{Host: j.Redis.Host, Port: j.Redis.Port, Prefix: j.Redis.Prefix}
	c.GeminiCLI = GeminiCLIConfig{ClientID: j.GeminiCLI.ClientID, ClientSecret: j.GeminiCLI.ClientSecret}
	c.Limits = LimitsConfig{SourceMinute: j.Limits.SourceMinute}
	c.Proxy = ProxyConfig{
		Type: j.Proxy.Type, Host: j.Proxy.Host, Port: j.Proxy.Port,
		User: j.Proxy.User, Pass: j.Proxy.Pass,
	}
	c.Timezone = j.Timezone
	c.Version = j.Version
	c.Debug = j.Debug
	return nil
}

// MarshalJSONConfig 把配置序列化成 JSON 载体（迁移与安装向导用）
//
// 缩进两空格、末尾换行：便于人工查看与 diff。
func MarshalJSONConfig(c *Config) ([]byte, error) {
	var j jsonConfig
	j.DB.Host, j.DB.Port, j.DB.Name = c.DB.Host, c.DB.Port, c.DB.Name
	j.DB.User, j.DB.Pass, j.DB.Charset = c.DB.User, c.DB.Pass, c.DB.Charset
	j.Redis.Host, j.Redis.Port, j.Redis.Prefix = c.Redis.Host, c.Redis.Port, c.Redis.Prefix
	j.GeminiCLI.ClientID, j.GeminiCLI.ClientSecret = c.GeminiCLI.ClientID, c.GeminiCLI.ClientSecret
	j.Limits.SourceMinute = c.Limits.SourceMinute
	j.Proxy.Type, j.Proxy.Host, j.Proxy.Port = c.Proxy.Type, c.Proxy.Host, c.Proxy.Port
	j.Proxy.User, j.Proxy.Pass = c.Proxy.User, c.Proxy.Pass
	j.Timezone, j.Version, j.Debug = c.Timezone, c.Version, c.Debug

	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// ---------------------------------------------------------------- PHP 载体（兼容）

// parsePHPConfig 解析 PHP 数组载体
//
// 刻意不做通用 PHP 解析（复杂度高、且我们从不执行 PHP），
// 只解析 config.php 这几种固定形态：'key' => 'value' / 'key' => 数字 / 嵌套 array ()。
func parsePHPConfig(c *Config, body string) {
	section := func(name string) string {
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
	get := func(sec, key string) string { return phpStringValue(sec, key) }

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
}

func atoi(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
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
