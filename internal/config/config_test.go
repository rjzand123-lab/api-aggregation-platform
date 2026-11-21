package config

import (
	"testing"
)

// TestLoadRealConfig 直接读现有 PHP 站点的 config.php
// 这是切换目录时「零配置迁移」的前提
func TestLoadRealConfig(t *testing.T) {
	c, err := Load("/www/wwwroot/aiapi.yiqit.top")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.DB.Host != "localhost" {
		t.Errorf("db.host = %q", c.DB.Host)
	}
	if c.DB.Name != "aiapi_yiqit_top" {
		t.Errorf("db.name = %q", c.DB.Name)
	}
	if c.DB.Port != 3306 {
		t.Errorf("db.port = %d", c.DB.Port)
	}
	if c.DB.Pass == "" {
		t.Error("db.pass empty — 解析失败")
	}
	if c.Redis.Host != "127.0.0.1" || c.Redis.Port != 6379 {
		t.Errorf("redis = %s:%d", c.Redis.Host, c.Redis.Port)
	}
	if c.Redis.Prefix != "aiapi:" {
		t.Errorf("redis.prefix = %q（必须与 PHP 一致，否则缓存串站）", c.Redis.Prefix)
	}
	if c.Timezone != "Asia/Shanghai" {
		t.Errorf("timezone = %q", c.Timezone)
	}
	if c.Limits.SourceMinute != 60 {
		t.Errorf("limits.source_minute = %d", c.Limits.SourceMinute)
	}
	if c.GeminiCLI.ClientID == "" {
		t.Error("gemini_cli.client_id 未解析")
	}
	t.Logf("db=%s@%s:%d/%s redis=%s:%d prefix=%s tz=%s ver=%s debug=%v",
		c.DB.User, c.DB.Host, c.DB.Port, c.DB.Name,
		c.Redis.Host, c.Redis.Port, c.Redis.Prefix, c.Timezone, c.Version, c.Debug)
}
