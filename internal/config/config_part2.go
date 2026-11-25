// 本文件由 config.go 按职责拆分而来（原文件超 200 行硬上限）。
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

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
