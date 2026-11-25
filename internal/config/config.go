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
	"fmt"
	"os"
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
