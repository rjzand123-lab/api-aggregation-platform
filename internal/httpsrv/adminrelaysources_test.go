package httpsrv

// relay_sources 投影的逐字段对拍测试。
//
// 为什么用对拍而不是断言具体值：这段投影的字段名/口径是**前端契约**，
// 值随数据库与上游变化，硬编码期望值只会变成噪音。唯一可靠的判据是
// 「与 PHP relay_source_items() 的输出一致」——PHP 是这两套实现的 oracle。
//
// 需要本机 PHP CLI 与同一份数据库；缺 PHP 或表不存在时跳过（不制造假失败）。
// 只比对结构与数值口径，凭据明文与 token 一律不参与比较。

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"aiapigo/internal/app"
)

// phpRelaySourcesOracle 跑 PHP 的 relay_source_items()，返回解析后的 items
//
// stub 掉 api_ok/api_err：路由文件直接 require 就会执行到末尾，这里只要数据。
const phpRelaySourcesOracle = `$config = require '/www/wwwroot/aiapi.yiqit.top/common/config.php';
$GLOBALS['config'] = $config;
require '/www/wwwroot/aiapi.yiqit.top/common/db.php';
require '/www/wwwroot/aiapi.yiqit.top/common/source-cache.php';
require '/www/wwwroot/aiapi.yiqit.top/common/relay.php';
require '/www/wwwroot/aiapi.yiqit.top/common/relay-account.php';
require '/www/wwwroot/aiapi.yiqit.top/common/relay-state.php';
require '/www/wwwroot/aiapi.yiqit.top/common/relay-account-ops.php';
require '/www/wwwroot/aiapi.yiqit.top/common/model-meta.php';
function api_ok(array $d): void { echo json_encode($d, JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES), "\n"; exit(0); }
function api_err(string $m, int $c = 400): void { exit(0); }
$route = 'relay_sources';
require '/www/wwwroot/aiapi.yiqit.top/api/admin-routes/relay-sources.php';
`

func phpRelaySourceItems(t *testing.T) []map[string]any {
	t.Helper()
	bin, err := exec.LookPath("php")
	if err != nil {
		t.Skip("没有 php CLI，跳过对拍")
	}
	out, err := exec.Command(bin, "-r", phpRelaySourcesOracle).Output()
	if err != nil {
		t.Skipf("PHP oracle 执行失败（%v），跳过对拍", err)
	}
	lines := strings.SplitN(string(out), "\n", 2)
	var doc struct {
		Items []map[string]any `json:"items"`
	}
	if json.Unmarshal([]byte(lines[0]), &doc) != nil {
		t.Skip("PHP oracle 输出不是预期 JSON，跳过对拍")
	}
	return doc.Items
}

// goRelaySourceItems 用 Go 实现产出同一份 items
func goRelaySourceItems(t *testing.T, s *Server) []map[string]any {
	t.Helper()
	protocols := []string{"trae", "kiro", "workbuddy", "gemini-cli", "qoder", "qwen-code", "iflow"}
	ph := make([]string, len(protocols))
	args := make([]any, len(protocols))
	for i, p := range protocols {
		ph[i], args[i] = "?", p
	}
	rows, err := s.App.DB.Query(
		`SELECT id, name, protocol, status, tier, base_url, models, priority, user_id
		 FROM api_sources WHERE protocol IN (`+strings.Join(ph, ",")+`) ORDER BY priority ASC, id ASC`, args...)
	if err != nil {
		t.Fatalf("查询源失败: %v", err)
	}
	states := s.App.RelayStateAll()
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.relaySourceItem(row, states))
	}
	return out
}

// TestRelaySourcesParity 与 PHP 逐字段对拍
func TestRelaySourcesParity(t *testing.T) {
	s := testServer(t)
	phpItems := phpRelaySourceItems(t)
	goItems := goRelaySourceItems(t, s)

	if len(phpItems) != len(goItems) {
		t.Fatalf("源条数不一致：PHP=%d Go=%d", len(phpItems), len(goItems))
	}
	for i := range phpItems {
		php, goIt := phpItems[i], goItems[i]
		if intOfAny(php, "id") != intOfAny(goIt, "id") {
			t.Fatalf("第 %d 行 id 不一致：PHP=%v Go=%v", i, php["id"], goIt["id"])
		}
		// 顶层标量字段：逐个比对（这是前端直接读的契约）
		for _, k := range []string{
			"name", "protocol", "protocol_name", "account", "base_url", "enabled",
			"key_count", "model_count", "priority", "account_supported",
			"accounts_exhausted", "accounts_unknown",
		} {
			if !jsonEqual(php[k], goIt[k]) {
				t.Errorf("源 %v 字段 %s 不一致：PHP=%v Go=%v", php["id"], k, php[k], goIt[k])
			}
		}
		// 合计剩余（浮点，容忍舍入）
		if diff := absDiff(php["credits_sum"], goIt["credits_sum"]); diff > 0.011 {
			t.Errorf("源 %v credits_sum 不一致：PHP=%v Go=%v", php["id"], php["credits_sum"], goIt["credits_sum"])
		}
		// 账号维度：条数 + 每个账号的 account_key / 积分口径
		// Go 侧是 []map[string]any（不是 []any），必须走 asSlice 归一，
		// 否则类型断言恒为 nil —— 会误报成「账号数 0 与 PHP 不一致」。
		pa := asSlice(php["accounts"])
		ga := asSlice(goIt["accounts"])
		if len(pa) != len(ga) {
			t.Errorf("源 %v 账号数不一致：PHP=%d Go=%d", php["id"], len(pa), len(ga))
			continue
		}
		for j := range pa {
			pm, _ := pa[j].(map[string]any)
			gm, _ := ga[j].(map[string]any)
			if !jsonEqual(pm["account_key"], gm["account_key"]) {
				t.Errorf("源 %v 账号 %d account_key 不一致：PHP=%v Go=%v",
					php["id"], j, pm["account_key"], gm["account_key"])
			}
			if !jsonEqual(pm["account"], gm["account"]) {
				t.Errorf("源 %v 账号 %d 标签不一致：PHP=%v Go=%v",
					php["id"], j, pm["account"], gm["account"])
			}
			if !jsonEqual(pm["enabled"], gm["enabled"]) {
				t.Errorf("源 %v 账号 %d enabled 不一致：PHP=%v Go=%v",
					php["id"], j, pm["enabled"], gm["enabled"])
			}
			// 积分与签到字段名必须完全一致（前端按字段名渲染，缺一个就是空列）
			for _, k := range []string{"remain", "total", "consumed", "ratio", "at", "error"} {
				pc := creditsOf(pm)
				gc := creditsOf(gm)
				if !jsonEqual(pc[k], gc[k]) {
					t.Errorf("源 %v 账号 %d credits.%s 不一致：PHP=%v Go=%v",
						php["id"], j, k, pc[k], gc[k])
				}
			}
			for _, k := range []string{"enabled", "start", "end", "next_at", "last_at", "last_date", "state", "message"} {
				pc := checkinOf(pm)
				gc := checkinOf(gm)
				if !jsonEqual(pc[k], gc[k]) {
					t.Errorf("源 %v 账号 %d checkin.%s 不一致：PHP=%v Go=%v",
						php["id"], j, k, pc[k], gc[k])
				}
			}
		}
		// 模型行：id / vision / multiplier 三个字段必须与 PHP 一致
		pmRows := asSlice(php["model_rows"])
		gmRows := asSlice(goIt["model_rows"])
		if len(pmRows) != len(gmRows) {
			t.Errorf("源 %v 模型行数不一致：PHP=%d Go=%d", php["id"], len(pmRows), len(gmRows))
			continue
		}
		for j := range pmRows {
			pm, _ := pmRows[j].(map[string]any)
			gm, _ := gmRows[j].(map[string]any)
			for _, k := range []string{"id", "vision"} {
				if !jsonEqual(pm[k], gm[k]) {
					t.Errorf("源 %v 模型 %d %s 不一致：PHP=%v Go=%v", php["id"], j, k, pm[k], gm[k])
				}
			}
			if diff := absDiff(pm["multiplier"], gm["multiplier"]); diff > 1e-9 {
				t.Errorf("源 %v 模型 %v multiplier 不一致：PHP=%v Go=%v",
					php["id"], pm["id"], pm["multiplier"], gm["multiplier"])
			}
		}
		// 凭据行的账号标签与积分（编辑弹窗靠它回填）
		pk := asSlice(php["keys"])
		gk := asSlice(goIt["keys"])
		if len(pk) != len(gk) {
			t.Errorf("源 %v 密钥行数不一致：PHP=%d Go=%d", php["id"], len(pk), len(gk))
			continue
		}
		for j := range pk {
			pm, _ := pk[j].(map[string]any)
			gm, _ := gk[j].(map[string]any)
			for _, k := range []string{"id", "note", "account", "account_key", "enabled"} {
				if !jsonEqual(pm[k], gm[k]) {
					t.Errorf("源 %v 密钥 %d %s 不一致：PHP=%v Go=%v", php["id"], j, k, pm[k], gm[k])
				}
			}
		}
	}
}

// TestRelaySourcesNoCredentialLeak 返回值里不得出现凭据明文
//
// 这是安全底线：relay_sources 是列表接口，一旦把 token 带出去，
// 任何有管理端只读权限的场景都能批量拿到上游凭据。
func TestRelaySourcesNoCredentialLeak(t *testing.T) {
	s := testServer(t)
	for _, it := range goRelaySourceItems(t, s) {
		blob, _ := json.Marshal(it)
		for _, needle := range []string{"accessToken", "refreshToken", "key_value", "jrt-", "pt-", "sk-"} {
			if strings.Contains(string(blob), needle) {
				t.Errorf("源 %v 的投影里出现了疑似凭据片段 %q", it["id"], needle)
			}
		}
	}
}

// TestRelaySourceItemShape 不带数据库也能验证字段齐全（防止以后新增字段时漏改）
func TestRelaySourceItemShape(t *testing.T) {
	s := testServer(t)
	row := map[string]any{
		"id": 1, "name": "测试渠道", "protocol": "qoder", "status": 1,
		"priority": 100, "base_url": "https://example.com", "models": `["m1"]`,
	}
	it := s.relaySourceItem(row, map[int]map[string]app.RelayState{})
	for _, k := range []string{
		"id", "name", "protocol", "protocol_name", "account", "keys", "accounts",
		"credits_sum", "accounts_exhausted", "accounts_unknown", "base_url", "enabled",
		"key_count", "models", "model_rows", "model_count", "priority",
		"account_supported", "credits", "checkin",
	} {
		if _, ok := it[k]; !ok {
			t.Errorf("投影缺少前端要读的字段 %q", k)
		}
	}
	// qoder 必须被判为支持账号视图，否则列表里「合计/可用性」整列是「—」
	if it["account_supported"] != true {
		t.Error("qoder 渠道应支持账号视图")
	}
	if it["protocol_name"] == "qoder" {
		t.Error("protocol_name 应取登记表里的展示名，不能回退成协议 id")
	}
}

// ---------------------------------------------------------------- 小工具

// asSlice 把任意切片归一成 []any
//
// Go 侧投影用的是 []map[string]any，PHP oracle 解出来是 []any；
// 直接对 Go 值做 .([]any) 断言会恒失败（值不是 nil 但类型不符），
// 表现为「PHP 有 N 个账号、Go 有 0 个」这种假差异。
func asSlice(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case []map[string]any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = x[i]
		}
		return out
	}
	return nil
}

func creditsOf(m map[string]any) map[string]any {
	v, _ := m["credits"].(map[string]any)
	if v == nil {
		return map[string]any{}
	}
	return v
}

func checkinOf(m map[string]any) map[string]any {
	v, _ := m["checkin"].(map[string]any)
	if v == nil {
		return map[string]any{}
	}
	return v
}

// jsonEqual 按 JSON 语义比较（数字统一成 float64 再比，避免 int/float 误判）
func jsonEqual(a, b any) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	var av, bv any
	if json.Unmarshal(ab, &av) != nil || json.Unmarshal(bb, &bv) != nil {
		return false
	}
	x, _ := json.Marshal(av)
	y, _ := json.Marshal(bv)
	return string(x) == string(y)
}

// absDiff 两个可能为 nil 的数值之差的绝对值（任一侧缺失视为 0）
func absDiff(a, b any) float64 {
	fa, _ := numOf(a)
	fb, _ := numOf(b)
	d := fa - fb
	if d < 0 {
		return -d
	}
	return d
}

func numOf(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case nil:
		return 0, false
	}
	return 0, false
}
