// 配置载体测试：JSON 与 PHP 两种格式必须解析出完全相同的配置
//
// 这是迁移安全性的核心保证：老部署的 config.php 与新部署的 config.json
// 在同一个站点上必须给出逐字段一致的结果，否则「换载体」会悄悄改变行为。
package config

import (
	"os"
	"path/filepath"
	"testing"
)

// phpSample 老式 PHP 数组载体（结构照抄真实 config.php，值用假数据）
const phpSample = `<?php
/** 集中配置文件（由安装系统生成） */
return array (
  'db' => 
  array (
    'host' => 'localhost',
    'port' => 3306,
    'name' => 'test_db',
    'user' => 'test_user',
    'pass' => 'p@ss\'word',
    'charset' => 'utf8mb4',
  ),
  'limits' => 
  array (
    'source_minute' => 60,
  ),
  'proxy' => 
  array (
    'type' => 'http',
    'host' => '10.0.0.1',
    'port' => 8080,
    'user' => 'proxyuser',
    'pass' => 'proxypass',
  ),
  'redis' => 
  array (
    'host' => '127.0.0.1',
    'port' => 6379,
    'prefix' => 'aiapi:',
  ),
  'gemini_cli' =>
  array (
    'client_id' => 'cid.apps.googleusercontent.com',
    'client_secret' => 'GOCSPX-secret',
  ),
  'timezone' => 'Asia/Shanghai',
  'version' => '1.2.0',
  'debug' => false,
);
`

// jsonSample 等价的 JSON 载体（值必须与 phpSample 完全相同）
const jsonSample = `{
  "db": {
    "host": "localhost",
    "port": 3306,
    "name": "test_db",
    "user": "test_user",
    "pass": "p@ss'word",
    "charset": "utf8mb4"
  },
  "redis": {
    "host": "127.0.0.1",
    "port": 6379,
    "prefix": "aiapi:"
  },
  "gemini_cli": {
    "client_id": "cid.apps.googleusercontent.com",
    "client_secret": "GOCSPX-secret"
  },
  "limits": {
    "source_minute": 60
  },
  "proxy": {
    "type": "http",
    "host": "10.0.0.1",
    "port": 8080,
    "user": "proxyuser",
    "pass": "proxypass"
  },
  "timezone": "Asia/Shanghai",
  "version": "1.2.0",
  "debug": false
}
`

// writeConfig 在临时目录里写入指定载体，返回站点根
func writeConfig(t *testing.T, name, content string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "common"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "common", name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// loadFresh 绕过 sync.Once 加载
func loadFresh(t *testing.T, root string) *Config {
	t.Helper()
	ResetForTest()
	defer ResetForTest()
	c, err := Load(root)
	if err != nil {
		t.Fatalf("加载失败：%v", err)
	}
	return c
}

func TestPHPAndJSONProduceIdenticalConfig(t *testing.T) {
	phpRoot := writeConfig(t, "config.php", phpSample)
	jsonRoot := writeConfig(t, "config.json", jsonSample)

	fromPHP := loadFresh(t, phpRoot)
	fromJSON := loadFresh(t, jsonRoot)

	if fromPHP.Source != "php" {
		t.Errorf("PHP 载体应标记 Source=php，得到 %q", fromPHP.Source)
	}
	if fromJSON.Source != "json" {
		t.Errorf("JSON 载体应标记 Source=json，得到 %q", fromJSON.Source)
	}

	// 逐字段比对（Root/RuntimeDir/Fingerprint 天然不同，不比）
	if fromPHP.DB != fromJSON.DB {
		t.Errorf("DB 不一致\nPHP:  %+v\nJSON: %+v", fromPHP.DB, fromJSON.DB)
	}
	if fromPHP.Redis != fromJSON.Redis {
		t.Errorf("Redis 不一致\nPHP:  %+v\nJSON: %+v", fromPHP.Redis, fromJSON.Redis)
	}
	if fromPHP.GeminiCLI != fromJSON.GeminiCLI {
		t.Errorf("GeminiCLI 不一致\nPHP:  %+v\nJSON: %+v", fromPHP.GeminiCLI, fromJSON.GeminiCLI)
	}
	if fromPHP.Limits != fromJSON.Limits {
		t.Errorf("Limits 不一致\nPHP:  %+v\nJSON: %+v", fromPHP.Limits, fromJSON.Limits)
	}
	if fromPHP.Proxy != fromJSON.Proxy {
		t.Errorf("Proxy 不一致\nPHP:  %+v\nJSON: %+v", fromPHP.Proxy, fromJSON.Proxy)
	}
	if fromPHP.Timezone != fromJSON.Timezone {
		t.Errorf("Timezone 不一致：%q vs %q", fromPHP.Timezone, fromJSON.Timezone)
	}
	if fromPHP.Version != fromJSON.Version {
		t.Errorf("Version 不一致：%q vs %q", fromPHP.Version, fromJSON.Version)
	}
	if fromPHP.Debug != fromJSON.Debug {
		t.Errorf("Debug 不一致：%v vs %v", fromPHP.Debug, fromJSON.Debug)
	}
}

func TestPHPQuoteEscaping(t *testing.T) {
	// PHP 单引号里的 \' 必须还原成 '（真实密码常含引号）
	root := writeConfig(t, "config.php", phpSample)
	c := loadFresh(t, root)
	if c.DB.Pass != "p@ss'word" {
		t.Fatalf("转义还原失败：得到 %q，期望 %q", c.DB.Pass, "p@ss'word")
	}
}

func TestJSONPreferredOverPHP(t *testing.T) {
	// 两个文件同时存在时必须用 JSON
	root := writeConfig(t, "config.php", phpSample)
	jsonPath := filepath.Join(root, "common", "config.json")
	// 把 db.name 改掉，用来区分到底读了哪个
	modified := jsonSample
	modified = replaceAll(modified, `"name": "test_db"`, `"name": "from_json"`)
	os.WriteFile(jsonPath, []byte(modified), 0o600)

	c := loadFresh(t, root)
	if c.Source != "json" {
		t.Fatalf("两者共存时应优先 JSON，得到 %q", c.Source)
	}
	if c.DB.Name != "from_json" {
		t.Fatalf("应读到 JSON 的值，得到 %q", c.DB.Name)
	}
}

func TestFallbackToPHPWhenNoJSON(t *testing.T) {
	root := writeConfig(t, "config.php", phpSample)
	c := loadFresh(t, root)
	if c.Source != "php" {
		t.Fatalf("没有 JSON 时应回退 PHP，得到 %q", c.Source)
	}
	if c.DB.Name != "test_db" {
		t.Fatalf("应读到 PHP 的值，得到 %q", c.DB.Name)
	}
}

func TestMissingConfigErrors(t *testing.T) {
	root := t.TempDir()
	ResetForTest()
	defer ResetForTest()
	if _, err := Load(root); err == nil {
		t.Fatalf("两种载体都不存在时应报错")
	}
}

func TestIncompleteDBErrors(t *testing.T) {
	// 缺 db.name 必须明确报错，不能带着空库名启动
	root := writeConfig(t, "config.json", `{"db":{"host":"localhost"}}`)
	ResetForTest()
	defer ResetForTest()
	if _, err := Load(root); err == nil {
		t.Fatalf("db.name 缺失时应报错")
	}
}

func TestDefaultsApplied(t *testing.T) {
	// 只给必填项，其余应拿到合理默认值
	root := writeConfig(t, "config.json", `{"db":{"host":"h","name":"n"}}`)
	c := loadFresh(t, root)
	if c.DB.Port != 3306 {
		t.Errorf("DB.Port 默认应为 3306，得到 %d", c.DB.Port)
	}
	if c.DB.Charset != "utf8mb4" {
		t.Errorf("Charset 默认应为 utf8mb4，得到 %q", c.DB.Charset)
	}
	if c.Timezone != "Asia/Shanghai" {
		t.Errorf("Timezone 默认应为 Asia/Shanghai，得到 %q", c.Timezone)
	}
	if c.Redis.Host != "127.0.0.1" || c.Redis.Port != 6379 {
		t.Errorf("Redis 默认应 127.0.0.1:6379，得到 %s:%d", c.Redis.Host, c.Redis.Port)
	}
}

func TestMarshalRoundTrip(t *testing.T) {
	// Marshal 出来的 JSON 必须能被解析回完全相同的配置（迁移工具依赖它）
	phpRoot := writeConfig(t, "config.php", phpSample)
	orig := loadFresh(t, phpRoot)

	data, err := MarshalJSONConfig(orig)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	jsonRoot := writeConfig(t, "config.json", string(data))
	back := loadFresh(t, jsonRoot)

	if back.DB != orig.DB {
		t.Errorf("往返后 DB 不一致\n原: %+v\n新: %+v", orig.DB, back.DB)
	}
	if back.Proxy != orig.Proxy {
		t.Errorf("往返后 Proxy 不一致\n原: %+v\n新: %+v", orig.Proxy, back.Proxy)
	}
	if back.GeminiCLI != orig.GeminiCLI {
		t.Errorf("往返后 GeminiCLI 不一致")
	}
}

func TestConfigFilePathSelection(t *testing.T) {
	// 两个都没有：返回 JSON 路径（报错文案指向应创建的文件）
	empty := t.TempDir()
	os.MkdirAll(filepath.Join(empty, "common"), 0o755)
	if got := ConfigFilePath(empty); got != JSONConfigPath(empty) {
		t.Errorf("无配置文件时应返回 JSON 路径，得到 %q", got)
	}

	// 只有 PHP：返回 PHP
	phpRoot := writeConfig(t, "config.php", phpSample)
	if got := ConfigFilePath(phpRoot); got != PHPConfigPath(phpRoot) {
		t.Errorf("只有 PHP 时应返回 PHP 路径，得到 %q", got)
	}

	// 有 JSON：返回 JSON
	jsonRoot := writeConfig(t, "config.json", jsonSample)
	if got := ConfigFilePath(jsonRoot); got != JSONConfigPath(jsonRoot) {
		t.Errorf("有 JSON 时应返回 JSON 路径，得到 %q", got)
	}
}

func replaceAll(s, old, new string) string {
	out := ""
	for {
		i := indexOf(s, old)
		if i < 0 {
			return out + s
		}
		out += s[:i] + new
		s = s[i+len(old):]
	}
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
