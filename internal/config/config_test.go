package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadRealConfig 用当前站点根加载真实配置
//
// 验证「配置能被正确解析」这条主链路。站点根优先取环境变量 API_ROOT，
// 其次用当前部署路径；两者都不可用时 skip（避免 CI 上假失败）。
//
// 不硬编码旧站点 aiapi.yiqit.top：该站已删除，硬编码会让测试永远失败，
// 看起来像代码坏了，实际只是环境缺失。
func TestLoadRealConfig(t *testing.T) {
	roots := []string{}
	if r := os.Getenv("API_ROOT"); r != "" {
		roots = append(roots, r)
	}
	roots = append(roots, "/www/wwwroot/api.yiqion.cn")

	var root string
	for _, r := range roots {
		if _, err := os.Stat(filepath.Join(r, "common")); err == nil {
			root = r
			break
		}
	}
	if root == "" {
		t.Skip("未找到站点根（设置 API_ROOT 或确认 /www/wwwroot/api.yiqion.cn 存在）")
	}

	ResetForTest()
	defer ResetForTest()
	c, err := Load(root)
	if err != nil {
		t.Fatalf("load %s: %v", root, err)
	}

	// 只断言「必然成立」的项：具体库名/前缀随部署而变，写死会让测试绑死在单台机器上
	if c.DB.Host == "" {
		t.Error("db.host 为空 — 解析失败")
	}
	if c.DB.Name == "" {
		t.Error("db.name 为空 — 解析失败")
	}
	if c.DB.Pass == "" {
		t.Error("db.pass 为空 — 解析失败")
	}
	if c.Redis.Host == "" || c.Redis.Port == 0 {
		t.Errorf("redis 解析异常: %s:%d", c.Redis.Host, c.Redis.Port)
	}
	if c.Timezone == "" {
		t.Error("timezone 为空")
	}
	if c.Source != "json" && c.Source != "php" {
		t.Errorf("Source 应为 json 或 php，得到 %q", c.Source)
	}
	t.Logf("source=%s db=%s@%s:%d/%s redis=%s:%d prefix=%s tz=%s",
		c.Source, c.DB.User, c.DB.Host, c.DB.Port, c.DB.Name,
		c.Redis.Host, c.Redis.Port, c.Redis.Prefix, c.Timezone)
}
