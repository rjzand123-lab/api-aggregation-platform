package password

import (
	"os"
	"testing"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// TestLiveAdminHashes 用真实库里的 admins.pass_hash 做结构识别
// （不验证明文——测试环境不知道密码，只确认算法能被正确解析）
func TestLiveAdminHashes(t *testing.T) {
	p := livePool(t)
	rows, err := p.Query("SELECT id, username, pass_hash FROM admins")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(rows) == 0 {
		t.Fatal("no admins found")
	}
	for _, r := range rows {
		h, _ := r["pass_hash"].(string)
		info, err := Identify(h)
		if err != nil {
			t.Fatalf("admin %v hash not identifiable: %v", r["username"], err)
		}
		t.Logf("admin=%v algo=%s needsUpgrade=%v", r["username"], info.Algo, info.NeedsUpgrade)
	}

	// users 表：全部存量哈希都必须可识别
	urows, err := p.Query("SELECT id, pass_hash FROM users")
	if err != nil {
		t.Fatalf("users query: %v", err)
	}
	for _, r := range urows {
		h, _ := r["pass_hash"].(string)
		if _, err := Identify(h); err != nil {
			t.Fatalf("user %v hash not identifiable: %v (hash prefix=%.10s)", r["id"], err, h)
		}
	}
	t.Logf("all %d user hashes identifiable", len(urows))
}

// livePool 从站点配置打开真实数据库连接
//
// 不硬编码旧站点 aiapi.yiqit.top 的库名与密码：该站已删除，硬编码会让
// 「存量密码哈希可识别」这类关键测试永久失败——它保护的正是「用户能否登录」。
//
// 站点根优先取 API_ROOT，其次当前部署路径；都不可用则 skip。
func livePool(t *testing.T) *mydb.Pool {
	t.Helper()
	roots := []string{}
	if r := os.Getenv("API_ROOT"); r != "" {
		roots = append(roots, r)
	}
	roots = append(roots, "/www/wwwroot/api.yiqion.cn")
	for _, root := range roots {
		cfg, err := config.Load(root)
		if err != nil || cfg == nil || cfg.DB.Host == "" || cfg.DB.Name == "" {
			continue
		}
		p := mydb.Open(mydb.Config{
			Host: cfg.DB.Host, Port: cfg.DB.Port,
			User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
			PoolSize: 2,
		})
		t.Cleanup(p.Close)
		return p
	}
	t.Skip("未找到可用站点配置（设置 API_ROOT 或确认 /www/wwwroot/api.yiqion.cn 存在）")
	return nil
}
