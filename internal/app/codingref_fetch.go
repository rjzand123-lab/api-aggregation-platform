// 编程参考数据自动标注（对应 PHP scripts/fetch-coding-ref.php）。
//
// 原理：拉取 OpenRouter 官方模型目录，优先用目录内 benchmarks 的实测基准
// （Artificial Analysis 编程指数 coding_index / DesignArena 代码类 ELO）折算 0-100 参考分，
// 无实测数据时回退解析厂商官方自述词义。
// 参考分 ≥ coding_ref_threshold（settings，默认 65）的模型自动勾选「编程」标签。
//
// 可信性：
//   - 只取「公开基准/厂商官方自述」作依据，不猜测、不编造
//   - coding_ref_note 记录来源与日期，可审计
//   - 人工填写过（coding_manual=1）的模型只更新信号分，不覆盖人工值
//   - 新加模型无需操作：全量扫描启用源，下次调度自动标注
package app

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	openRouterModelsURL = "https://openrouter.ai/api/v1/models"
	openRouterTimeout   = 30 * time.Second
)

// ORModel OpenRouter 目录条目
type ORModel struct {
	Desc        string
	CodingIndex *int
	CodeElo     *int
}

// FetchOpenRouterCatalog 拉 OpenRouter 目录，返回 map[小写模型id]ORModel
func FetchOpenRouterCatalog() map[string]ORModel {
	req, err := http.NewRequest(http.MethodGet, openRouterModelsURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "api-gateway/1.0 (coding-ref-fetcher)")
	client := &http.Client{Timeout: openRouterTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil
	}
	var j struct {
		Data []map[string]any `json:"data"`
	}
	if json.Unmarshal(body, &j) != nil || j.Data == nil {
		return nil
	}

	out := make(map[string]ORModel, len(j.Data))
	for _, m := range j.Data {
		id, _ := m["id"].(string)
		if id == "" {
			continue
		}
		entry := ORModel{Desc: strOf(m, "description")}
		// 实测基准：Artificial Analysis 编程指数
		if bench, ok := m["benchmarks"].(map[string]any); ok {
			if aa, ok := bench["artificial_analysis"].(map[string]any); ok {
				if v, ok := aa["coding_index"]; ok && v != nil {
					if f, ok := toFloat(v); ok {
						n := roundHalfUp(f)
						entry.CodingIndex = &n
					}
				}
				// coding_index 目前全量为 null（2026-11-27 实测：219 个有 AA
				// 数据的模型里非空 0 个），只认它等于永远拿不到参考值。
				// 回落用同对象下真实有值的两项加权：
				//   0.7 × engineering_index（工程/编码维度）+ 0.3 × intelligence_index
				// 实测该综合分最低 9、中位 35.3、最高 70.4。
				if entry.CodingIndex == nil {
					eng, _ := toFloat(aa["engineering_index"])
					intel, _ := toFloat(aa["intelligence_index"])
					switch {
					case eng > 0 && intel > 0:
						n := roundHalfUp(eng*0.7 + intel*0.3)
						entry.CodingIndex = &n
					case eng > 0:
						n := roundHalfUp(eng)
						entry.CodingIndex = &n
					}
				}
			}
			// DesignArena 代码类 ELO
			if da, ok := bench["design_arena"].([]any); ok {
				for _, item := range da {
					im, ok := item.(map[string]any)
					if !ok {
						continue
					}
					if strOf(im, "category") == "codecategories" && im["elo"] != nil {
						n := intOf(im, "elo")
						entry.CodeElo = &n
						break
					}
				}
			}
		}
		out[strings.ToLower(id)] = entry
	}
	return out
}

// CollectModelsForRef 收集待标注模型：全部启用源的 models 列表
func (a *App) CollectModelsForRef() []struct{ SID int; Model string } {
	var out []struct{ SID int; Model string }
	rows, err := a.DB.Query("SELECT id, models FROM api_sources WHERE status = 1")
	if err != nil {
		return out
	}
	for _, r := range rows {
		sid := intOf(r, "id")
		for _, m := range jsonStrings(strOf(r, "models")) {
			if m == "" || m == "*" {
				continue
			}
			out = append(out, struct{ SID int; Model string }{sid, m})
		}
	}
	return out
}

// ORFindModel 在 OpenRouter 目录里找模型：裸名 → 全名（任意斜杠前缀）→ 反向前缀
func ORFindModel(model string, catalog map[string]ORModel) string {
	model = strings.ToLower(model)
	if _, ok := catalog[model]; ok {
		return model
	}
	base := model
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	for orID := range catalog {
		orBase := orID
		if i := strings.LastIndex(orBase, "/"); i >= 0 {
			orBase = orBase[i+1:]
		}
		if orBase == base {
			return orID
		}
	}
	return ""
}

// CodingRefThreshold 编程勾选阈值（settings，默认 50）
//
// 2026-11-27 由 65 下调到 50：参考值的口径从「coding_index」换成了
// 「0.7×工程指数 + 0.3×综合智能」，后者分布更低（实测最低 9、中位 35.3、
// 最高 70.4），沿用 65 只能命中 12 个左右，几乎等于不标。
// 取 50 命中 26/108（约前 24%），且明显高于中位数，不会滥标。
//
// 仍可由后台 settings 的 coding_ref_threshold 覆盖。
func (a *App) CodingRefThreshold() int {
	v := a.SettingInt("coding_ref_threshold", 50)
	if v >= 10 && v <= 100 {
		return v
	}
	return 65
}

// RefUpdateResult 标注结果统计
type RefUpdateResult struct {
	CatalogSize int
	Targets     int
	Matched     int
	Changed     int
	Skipped     int
}
