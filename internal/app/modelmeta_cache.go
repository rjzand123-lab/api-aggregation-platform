// model_meta 全量缓存（2026-12-06）。
//
// ## 为什么单独一个文件
//
// 改造前 ModelMetaAll 只有 L1 5 秒缓存，是每个 API 请求都要走的路径
// （判断模型能力 / 上下文长度 / 思考模式），5 秒一到就全表扫一遍 603 行。
// 加上 Redis 永久层后读路径变成 L1 → Redis → DB，modelmeta.go 会超出
// 200 行目标线，按职责把「缓存怎么读写、怎么失效」拆到这里。
//
// ## 规则（与 contentblock.go / announcement_cache.go 一致，不要再改）
//
//	读：L1(5s) → Redis(永久) → DB，命中后逐层回填
//	写：先写 DB，成功后才删缓存（顺序不能反）
//
// **Redis 层一律永久，不设过期时间**：正确性由写路径主动删键保证，
// 见 ModelMetaInvalidate。过期时间只会让「恰好过期的那一次读」去撞数据库，
// 对减负没有帮助。
//
// ## 明确不做的两件事
//
//   - 不调用 SetEX / TTL：永久缓存只能走 Set（不带 EX）。
//     SetEX 传 -1 会被 Redis 当成非法 TTL 直接报错，缓存永远写不进去。
//   - 空结果不写缓存：一次「恰好此时还没探测出任何标签」的读
//     会把空表钉死成永久值，管理员怎么改都看不到效果。
//
// ## 没有做 Redis 实例指纹
//
// contentblock_epoch.go 那套 run_id 指纹用来防「Redis 从旧 RDB 恢复后
// 被 DEL 的旧键复活」。这里没有接：model_meta 是探测/后台写入的高频
// 变更表，几乎所有路径都会主动失效，且 603 行的重建成本远低于内容库。
// 若将来出现「改了能力值但一直读旧值」的排查需求，照 contentblock_epoch.go
// 加一份同样的机制即可。
package app

import (
	"encoding/json"
	"log"
	"time"
)

// modelMetaCacheKey model_meta 全量缓存的键
//
// 保持与改造前一致：既有失效调用点（以及其它模块的排查习惯）都认这个键名。
const modelMetaCacheKey = "model_meta_all"

// modelMetaL1TTL 进程内缓存时长
//
// 与内容库、公告一致取 5 秒：L1 无法被其它实例的写操作通知到，
// 只能靠自身过期收敛。真正省数据库压力的是 Redis 那一层。
const modelMetaL1TTL = 5 * time.Second

// modelMetaCacheVersion 缓存结构版本
//
// ModelMeta 新增字段时**必须**递增它：Redis 里是永久缓存，
// 旧格式解出来的新字段会是零值，且没有任何过期机制会纠正它。
// 版本不符时当作未命中，回源重建（modelMetaDecode）。
const modelMetaCacheVersion = 1

// modelMetaCacheEnvelope 缓存信封
//
// 外面包一层版本号而不是直接序列化 map：见 modelMetaCacheVersion 的理由。
type modelMetaCacheEnvelope struct {
	Version int                           `json:"v"`
	Data    map[int]map[string]*ModelMeta `json:"d"`
}

// modelMetaCached 带缓存的读取（三态：命中返回 / miss 回源回填 / 空结果不回填）
func (a *App) modelMetaCached(load func() map[int]map[string]*ModelMeta) map[int]map[string]*ModelMeta {
	// L1
	if a.l1 != nil {
		if v, ok := a.l1.get(modelMetaCacheKey); ok {
			if m, ok := v.(map[int]map[string]*ModelMeta); ok {
				return m
			}
		}
	}

	// Redis（DB 不可用时跳过，避免无谓连接）
	if a.Redis != nil && a.DB != nil {
		if raw, err := a.Redis.Get(modelMetaCacheKey); err == nil && raw != "" {
			if m := modelMetaDecode(raw); m != nil {
				a.modelMetaCacheL1(m)
				return m
			}
		}
	}

	// 回源
	out := load()
	if len(out) == 0 {
		// 空结果不缓存：见文件头「明确不做的两件事」
		return out
	}
	a.modelMetaCacheStore(out)
	a.modelMetaCacheL1(out)
	return out
}

// modelMetaCacheL1 写进程内缓存
func (a *App) modelMetaCacheL1(m map[int]map[string]*ModelMeta) {
	if a.l1 == nil {
		return
	}
	a.l1.set(modelMetaCacheKey, m, modelMetaL1TTL)
}

// modelMetaCacheStore 写 Redis —— **一律永久，不设任何过期时间**
func (a *App) modelMetaCacheStore(m map[int]map[string]*ModelMeta) {
	if a.Redis == nil {
		return
	}
	raw := modelMetaEncode(m)
	if raw == "" {
		return
	}
	if err := a.Redis.Set(modelMetaCacheKey, raw); err != nil {
		// 写不进去不影响本次返回（数据是刚查出来的），但留痕便于排查
		log.Printf("model_meta 缓存写入失败：%v", err)
	}
}

// ModelMetaInvalidate 失效 model_meta 全量缓存（L1 + Redis）
//
// **任何**写入 model_meta 的路径在写库成功后都必须调用它，否则旧值会被
// 永久读下去（Redis 层没有过期兜底）。写在前、删在后：先删再写会让
// 并发读把旧值重新灌回缓存。
func (a *App) ModelMetaInvalidate() {
	if a == nil {
		return
	}
	// L1 在本进程内，删除不会失败
	if a.l1 != nil {
		a.l1.del(modelMetaCacheKey)
	}
	if a.Redis == nil {
		return
	}
	if _, err := a.Redis.Del(modelMetaCacheKey); err != nil {
		// 与内容库同因：删失败必须留痕并登记补删，否则旧标签永远不消失
		log.Printf("model_meta 缓存失效失败（已登记重试）%s：%v", modelMetaCacheKey, err)
		a.modelMetaInvalidatePending(modelMetaCacheKey)
	}
}

// modelMetaEncode 全量表 → 缓存字节
//
// map[int]map[string]*ModelMeta 直接交给 encoding/json：Go 的 JSON
// 编码器支持整数 map 键（写成字符串键），解回来仍是 int，不需要手写转换。
// 指针字段（Multiplier / ContextWindow 等）编码为值或 null，
// 反序列化时正确恢复成「有值 / nil 三态」，不会把 nil 变成 0。
func modelMetaEncode(m map[int]map[string]*ModelMeta) string {
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(modelMetaCacheEnvelope{Version: modelMetaCacheVersion, Data: m})
	if err != nil {
		return ""
	}
	return string(b)
}

// modelMetaDecode 缓存字节 → 全量表；解不出来返回 nil（视为未命中，回源自愈）
//
// 不返回 error：缓存里出现无法解析的内容只有两种可能——旧格式残留、
// 或别处误写了这个键。两种情况都该当作「缓存没有」，直接回源。
func modelMetaDecode(raw string) map[int]map[string]*ModelMeta {
	if raw == "" {
		return nil
	}
	var env modelMetaCacheEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return nil
	}
	if env.Version != modelMetaCacheVersion || len(env.Data) == 0 {
		return nil
	}
	return env.Data
}
