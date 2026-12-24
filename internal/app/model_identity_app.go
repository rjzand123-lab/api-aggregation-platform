// 模型身份的 App 入口：按三态开关查绑定表、回退旧别名层，并暴露上游名/能力名辅助。
package app

import (
	"log"
	"strings"
	"sync"
	"time"
)

const tableModelVersionsIdentity = "model_versions"

// ResolveModelIdentityFor 请求链路唯一入口：绑定优先，按 model_bindings_source 三态决定回退。
func (a *App) ResolveModelIdentityFor(src map[string]any, clientModel string) ModelIdentity {
	if a == nil {
		return ResolveModelIdentity(src, clientModel)
	}
	mode := a.ModelBindingsSource()
	var binding *ModelBinding
	if mode != "legacy" {
		alias := strings.TrimSpace(clientModel)
		if sid := intOf(src, "id"); sid > 0 {
			if b, ok := a.ResolveUpstreamModel(sid, alias); ok {
				binding = b
			}
		}
	}
	id := resolveModelIdentity(src, clientModel, binding, mode, modelIdentityBase(src, clientModel))
	if mode == "both" && binding == nil && !strings.EqualFold(id.SourceModelID, id.ClientAlias) {
		logModelBindingsDiff(id)
	}
	if id.UpstreamVersion == "" {
		id.UpstreamVersion = a.upstreamModelVersion(id.CapabilityModelID)
	}
	return id
}

// UpstreamModelFor 上游发送名（model_map 已应用）；供探针/预处理/故障切换等直调点替换。
func (a *App) UpstreamModelFor(src map[string]any, model string) string {
	return a.ResolveModelIdentityFor(src, model).UpstreamModelNameOf()
}

// CapabilityModelNameFor 能力归属模型名（默认源内身份，model_map_capability 命中则覆盖）。
func (a *App) CapabilityModelNameFor(src map[string]any, model string) string {
	return a.ResolveModelIdentityFor(src, model).CapabilityModelID
}

// SnapshotForIdentity 取有效能力并在开关打开时写快照；返回快照 id（未命中/关闭=0）。
func (a *App) SnapshotForIdentity(srcID int, id ModelIdentity) int64 {
	if a == nil || srcID <= 0 || strings.TrimSpace(id.CapabilityModelID) == "" {
		return 0
	}
	cap, ok := a.EffectiveCapability(srcID, id.CapabilityModelID)
	if !ok || cap == nil || !cap.hasAny() || !a.ModelCenterSnapshotWrite() {
		return 0
	}
	snapID, err := a.SnapshotCapability(srcID, id.CapabilityModelID, *cap, "declared")
	if err != nil {
		return 0
	}
	return snapID
}

// upstreamModelVersion 尽力读取 model_versions 当前版本；表缺失/失败返回空，不阻断请求。
func (a *App) upstreamModelVersion(modelKey string) string {
	modelKey = strings.TrimSpace(modelKey)
	if a == nil || a.DB == nil || modelKey == "" {
		return ""
	}
	cacheKey := "mc:upver:" + strings.ToLower(modelKey)
	if a.l1 != nil {
		if v, ok := a.l1.get(cacheKey); ok {
			s, _ := v.(string)
			return s
		}
	}
	row, err := a.DB.QueryRow(
		"SELECT version FROM "+tableModelVersionsIdentity+
			" WHERE scope = 'upstream' AND model_key = ? AND status = 1 ORDER BY id DESC LIMIT 1", modelKey)
	ver := ""
	if err == nil {
		ver = strings.TrimSpace(strOf(row, "version"))
	}
	if a.l1 != nil {
		a.l1.set(cacheKey, ver, 5*time.Second)
	}
	return ver
}

// 差异日志去重（both 模式下绑定未命中回退旧列会按源×模型只记一次，避免热路径刷屏）。
var bindingsDiffLog = struct {
	sync.Mutex
	seen map[string]bool
}{seen: map[string]bool{}}

func logModelBindingsDiff(id ModelIdentity) {
	key := Itoa(id.SourceID) + "\x00" + strings.ToLower(id.ClientAlias)
	bindingsDiffLog.Lock()
	if bindingsDiffLog.seen[key] || len(bindingsDiffLog.seen) >= 512 {
		bindingsDiffLog.Unlock()
		return
	}
	bindingsDiffLog.seen[key] = true
	bindingsDiffLog.Unlock()
	log.Printf("model_bindings_source=both 差异：渠道 %d 公共模型 %q 绑定表未命中，回退旧列得到 %q（源模型）",
		id.SourceID, id.ClientAlias, id.SourceModelID)
}
