# `项目概述`

<cite>
**本文引用的文件**

- [404.html](file://404.html)
- [README.md](file://README.md)
- [install_cmd.go](file://cmd/aiapigo/install_cmd.go)
- [main.go](file://cmd/aiapigo/main.go)
- [maintenance.go](file://cmd/aiapigo/maintenance.go)
- [maintenance_probe.go](file://cmd/aiapigo/maintenance_probe.go)
- [main.go](file://cmd/backfillsession/main.go)
- [config.json](file://common/config.json)
- [gemini-cli-secret.md](file://deploy/gemini-cli-secret.md)
- [register-machine.md](file://docs/register-machine.md)
- [index.html](file://index.html)
- [abilities.go](file://internal/app/abilities.go)
</cite>

## 目录
1. [简介](#简介)
2. [核心组件](#核心组件)
3. [架构总览](#架构总览)
4. [详细分析](#详细分析)
5. [依赖分析](#依赖分析)
6. [性能考虑](#性能考虑)
7. [结论](#结论)

## 简介

`项目概述` 覆盖 1610 个文件，共 210511 行，其中按路径识别的测试文件有 293 个。文件类型分布为 css 65 个、go 1139 个、html 47 个、javascript 323 个、json 14 个、markdown 10 个、python 11 个、text 1 个。图谱记录了 6971 个符号定义和 36607 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [404.html](file://404.html)、[README.md](file://README.md)、[install_cmd.go](file://cmd/aiapigo/install_cmd.go)

## 核心组件

### 文件自述（首行摘录）

- [README.md L1](file://README.md#L1) · `aiapigo —— 纯 Go 的 AI API 聚合网关`
- [install_cmd.go L1](file://cmd/aiapigo/install_cmd.go#L1) · `全新安装（-install）与监听地址解析。`
- [main.go L1](file://cmd/aiapigo/main.go#L1) · `aiapigo —— 纯 Go 的 AI API 聚合网关。`
- [maintenance.go L1](file://cmd/aiapigo/maintenance.go#L1) · `维护子命令：供运维脚本使用的底层原语`
- [maintenance_probe.go L1](file://cmd/aiapigo/maintenance_probe.go#L1) · `维护子命令 probe-input：实测某源的输入上限。`
- [main.go L1](file://cmd/backfillsession/main.go#L1) · `历史请求日志的会话标识回填（一次性运维命令，2026-12-15）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [404.html](file://404.html) | html · 49 | 未抽取到符号，按文件查看 |
| [README.md](file://README.md) | markdown · 266 | 未抽取到符号，按文件查看 |
| [install_cmd.go](file://cmd/aiapigo/install_cmd.go) | go · 47 | `runInstall` [install_cmd.go L19](file://cmd/aiapigo/install_cmd.go#L19)、`portOf` [install_cmd.go L42](file://cmd/aiapigo/install_cmd.go#L42) |
| [main.go](file://cmd/aiapigo/main.go) | go · 222 | `main` [main.go L20](file://cmd/aiapigo/main.go#L20)、`runInstallServer` [main.go L186](file://cmd/aiapigo/main.go#L186)、`logInstallResult` [main.go L204](file://cmd/aiapigo/main.go#L204) |
| [maintenance.go](file://cmd/aiapigo/maintenance.go) | go · 165 | `runMaintenance` [maintenance.go L34](file://cmd/aiapigo/maintenance.go#L34) |
| [maintenance_probe.go](file://cmd/aiapigo/maintenance_probe.go) | go · 88 | `runProbeInput` [maintenance_probe.go L29](file://cmd/aiapigo/maintenance_probe.go#L29)、`ladderFrom` [maintenance_probe.go L80](file://cmd/aiapigo/maintenance_probe.go#L80) |
| [main.go](file://cmd/backfillsession/main.go) | go · 121 | `main` [main.go L17](file://cmd/backfillsession/main.go#L17)、`fingerprintOf` [main.go L76](file://cmd/backfillsession/main.go#L76)、`intOf` [main.go L97](file://cmd/backfillsession/main.go#L97)、`strOf` [main.go L113](file://cmd/backfillsession/main.go#L113) |
| [config.json](file://common/config.json) | json · 32 | 未抽取到符号，按文件查看 |
| [gemini-cli-secret.md](file://deploy/gemini-cli-secret.md) | markdown · 64 | 未抽取到符号，按文件查看 |
| [register-machine.md](file://docs/register-machine.md) | markdown · 117 | 未抽取到符号，按文件查看 |
| [index.html](file://index.html) | html · 144 | 未抽取到符号，按文件查看 |
| [abilities.go](file://internal/app/abilities.go) | go · 238 | `abilitiesCacheKey` [abilities.go L14](file://internal/app/abilities.go#L14)、`AbilitiesLookup` [abilities.go L20](file://internal/app/abilities.go#L20)、`AbilitiesClearCache` [abilities.go L65](file://internal/app/abilities.go#L65)、`RouteUseAbilities` [abilities.go L81](file://internal/app/abilities.go#L81) |


**章节来源** [README.md L1](file://README.md#L1)、[install_cmd.go L1](file://cmd/aiapigo/install_cmd.go#L1)、[main.go L1](file://cmd/aiapigo/main.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["runInstall · install_cmd.go L19"]
 N2["Load · config.go L93"]
 N1 -->|L20| N2
 N3["main · main.go L20"]
 N4["runMaintenance · maintenance.go L34"]
 N3 -->|L39| N4
 N5["runInstallServer · main.go L186"]
 N6["Handler · installserver.go L25"]
 N5 -->|L189| N6
 N7["logInstallResult · main.go L204"]
 N8["WriteInitialPasswordFile · install.go L199"]
 N7 -->|L209| N8
 N9["HashArgon2id · password.go L45"]
 N4 -->|L37| N9
 N10["runProbeInput · maintenance_probe.go L29"]
 N11["ladderFrom · maintenance_probe.go L80"]
 N10 -->|L47| N11
 N12["main · main.go L17"]
 N13["New · app.go L56"]
 N12 -->|L23| N13
 N14["fingerprintOf · main.go L76"]
 N15["PayloadRead · payload.go L152"]
 N14 -->|L80| N15
```

**图表来源** [install_cmd.go L20](file://cmd/aiapigo/install_cmd.go#L20)、[main.go L39](file://cmd/aiapigo/main.go#L39)、[main.go L189](file://cmd/aiapigo/main.go#L189)、[main.go L209](file://cmd/aiapigo/main.go#L209)、[maintenance.go L37](file://cmd/aiapigo/maintenance.go#L37)、[maintenance_probe.go L47](file://cmd/aiapigo/maintenance_probe.go#L47)、[main.go L23](file://cmd/backfillsession/main.go#L23)、[main.go L80](file://cmd/backfillsession/main.go#L80)


**章节来源** [install_cmd.go L20](file://cmd/aiapigo/install_cmd.go#L20)、[main.go L39](file://cmd/aiapigo/main.go#L39)、[maintenance.go L37](file://cmd/aiapigo/maintenance.go#L37)

## 详细分析

全库按目录组织，当前记录了 36607 条静态调用边。下表选取调用位置，完整边集及证据类型保存在 graph.json。

### 生产入口与示例

表中的形参需由调用方按声明准备。示例值只演示调用形式，可能触发输入校验。

- `main`（`cmd/aiapigo`） `func main()` · [main.go L20](file://cmd/aiapigo/main.go#L20)
- `main`（`cmd/backfillsession`） `func main()` · [main.go L17](file://cmd/backfillsession/main.go#L17)
- `main`（`tools/riskctl`） `func main()` · [main.go L38](file://tools/riskctl/main.go#L38)
- `main`（`tools/risktrain`） `func main()` · [main.go L16](file://tools/risktrain/main.go#L16)
- `main`（`tools/riskvariant`） `func main()` · [main.go L71](file://tools/riskvariant/main.go#L71)

本范围缺少适合用简单输入演示的公开函数。请先核对上列声明和调用点，确认参数构造方式与副作用。


### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `adminUserGrant` 到 `Query`

1. `adminUserGrant` [adminusergrant.go L13](file://internal/httpsrv/adminusergrant.go#L13)。接收者 `*Server`。签名 `func(w http.ResponseWriter, r *http.Request, route string, sess *session)`。调用见 `s.grantGet(w, r)`。
2. `grantGet` [adminusergrant_get.go L16](file://internal/httpsrv/adminusergrant_get.go#L16)。接收者 `*Server`。签名 `func(w http.ResponseWriter, r *http.Request)`。调用见 `s.App.UserGrantSet(uid)`。
3. `UserGrantSet` [grantbridge.go L30](file://internal/app/grantbridge.go#L30)。接收者 `*App`。签名 `func(userID int) *usergrant.GrantSet`。调用见 `return a.grantStore().GetSet(userID)`。
4. `GetSet` [store.go L45](file://internal/app/usergrant/store.go#L45)。接收者 `*Store`。签名 `func(userID int) *GrantSet`。调用 `s.DB.Query`。调用后若 `err != nil` [store.go L85](file://internal/app/usergrant/store.go#L85)，执行 `return NewGrantSet(nil)` [store.go L88](file://internal/app/usergrant/store.go#L88)。
5. `Query` [mydb.go L106](file://internal/mydb/mydb.go#L106)。接收者 `*Pool`。签名 `func(sql string, args ...any) ([]map[string]any, error)`。局部判断 `err != nil` [mydb.go L112](file://internal/mydb/mydb.go#L112)，成立时执行 `return nil, err` [mydb.go L113](file://internal/mydb/mydb.go#L113)。
- **变更影响** 若调整 `Query`，还需检查 `main` 在 [main.go L30](file://cmd/backfillsession/main.go#L30) 的调用。

```mermaid
flowchart TD
 F0["adminUserGrant · adminusergrant.go L13"]
 F0 -->|调用 L16| F1["grantGet · adminusergrant_get.go L16"]
 F1 -->|调用 L33| F2["UserGrantSet · grantbridge.go L30"]
 F2 -->|调用 L31| F3["GetSet · store.go L45"]
 F3 -->|调用 L78| F4["Query · mydb.go L106"]
```

**图表来源** [adminusergrant.go L16](file://internal/httpsrv/adminusergrant.go#L16)、[adminusergrant_get.go L33](file://internal/httpsrv/adminusergrant_get.go#L33)、[grantbridge.go L31](file://internal/app/grantbridge.go#L31)、[store.go L78](file://internal/app/usergrant/store.go#L78)

#### 从 `grantAdd` 到 `Exec`

1. `grantAdd` [adminusergrant.go L36](file://internal/httpsrv/adminusergrant.go#L36)。接收者 `*Server`。签名 `func(w http.ResponseWriter, r *http.Request, sess *session)`。调用见 `err := s.App.GrantAddBatch(g)`。局部判断 `!ok` [adminusergrant.go L53](file://internal/httpsrv/adminusergrant.go#L53)，成立时执行 `return` [adminusergrant.go L54](file://internal/httpsrv/adminusergrant.go#L54)。
2. `GrantAddBatch` [grantbridge.go L137](file://internal/app/grantbridge.go#L137)。接收者 `*App`。签名 `func(g *usergrant.Grant) error`。调用见 `return a.grantStore().AddBatch(g)`。
3. `AddBatch` [store.go L197](file://internal/app/usergrant/store.go#L197)。接收者 `*Store`。签名 `func(g *Grant) error`。调用见 `err := s.AddBatchRow(g, expire, enabled)`。局部判断 `s.DB == nil || g == nil || g.UserID <= 0` [store.go L198](file://internal/app/usergrant/store.go#L198)，成立时执行 `return nil` [store.go L199](file://internal/app/usergrant/store.go#L199)。
4. `AddBatchRow` [store_orderno.go L60](file://internal/app/usergrant/store_orderno.go#L60)。接收者 `*Store`。签名 `func(g *Grant, expire any, enabled int) error`。调用位于 `orderNoColState.Load() != orderNoMissing` 成立的分支 [store_orderno.go L67](file://internal/app/usergrant/store_orderno.go#L67)。调用见 `_, _, err := s.DB.Exec(insertBatchWithOrderNo, withNo...)`。末尾为 `return err` [store_orderno.go L81](file://internal/app/usergrant/store_orderno.go#L81)。
5. `Exec` [mydb.go L136](file://internal/mydb/mydb.go#L136)。接收者 `*Pool`。签名 `func(sql string, args ...any) (int64, int64, error)`。局部判断 `err != nil` [mydb.go L140](file://internal/mydb/mydb.go#L140)，成立时执行 `return 0, 0, err` [mydb.go L141](file://internal/mydb/mydb.go#L141)。
- **变更影响** 若调整 `Exec`，还需检查 `runMaintenance` 在 [maintenance.go L64](file://cmd/aiapigo/maintenance.go#L64) 的调用。

```mermaid
flowchart TD
 F0["grantAdd · adminusergrant.go L36"]
 F0 -->|调用 L64| F1["GrantAddBatch · grantbridge.go L137"]
 F1 -->|调用 L138| F2["AddBatch · store.go L197"]
 F2 -->|调用 L211| F3["AddBatchRow · store_orderno.go L60"]
 F3 -->|调用 L69| F4["Exec · mydb.go L136"]
```

**图表来源** [adminusergrant.go L64](file://internal/httpsrv/adminusergrant.go#L64)、[grantbridge.go L138](file://internal/app/grantbridge.go#L138)、[store.go L211](file://internal/app/usergrant/store.go#L211)、[store_orderno.go L69](file://internal/app/usergrant/store_orderno.go#L69)

- E1 · `runInstall` 在 [install_cmd.go L20](file://cmd/aiapigo/install_cmd.go#L20) 调用 `Load`，目标定义见 [config.go L93](file://internal/config/config.go#L93)。
- E2 · `main` 在 [main.go L39](file://cmd/aiapigo/main.go#L39) 调用 `runMaintenance`，目标定义见 [maintenance.go L34](file://cmd/aiapigo/maintenance.go#L34)。
- E3 · `runInstallServer` 在 [main.go L189](file://cmd/aiapigo/main.go#L189) 调用 `Handler`，目标定义见 [installserver.go L25](file://internal/httpsrv/installserver.go#L25)。
- E4 · `logInstallResult` 在 [main.go L209](file://cmd/aiapigo/main.go#L209) 调用 `WriteInitialPasswordFile`，目标定义见 [install.go L199](file://internal/install/install.go#L199)。
- E5 · `runMaintenance` 在 [maintenance.go L37](file://cmd/aiapigo/maintenance.go#L37) 调用 `HashArgon2id`，目标定义见 [password.go L45](file://internal/password/password.go#L45)。
- E6 · `runProbeInput` 在 [maintenance_probe.go L47](file://cmd/aiapigo/maintenance_probe.go#L47) 调用 `ladderFrom`，目标定义见 [maintenance_probe.go L80](file://cmd/aiapigo/maintenance_probe.go#L80)。
- E7 · `main` 在 [main.go L23](file://cmd/backfillsession/main.go#L23) 调用 `New`，目标定义见 [app.go L56](file://internal/app/app.go#L56)。
- E8 · `fingerprintOf` 在 [main.go L80](file://cmd/backfillsession/main.go#L80) 调用 `PayloadRead`，目标定义见 [payload.go L152](file://internal/app/payload.go#L152)。
- E9 · `intOf` 在 [main.go L106](file://cmd/backfillsession/main.go#L106) 调用 `AtoiSafe`，目标定义见 [levels.go L130](file://internal/app/levels.go#L130)。
- E10 · `AbilitiesLookup` 在 [abilities.go L24](file://internal/app/abilities.go#L24) 调用 `abilitiesCacheKey`，目标定义见 [abilities.go L14](file://internal/app/abilities.go#L14)。
- E11 · `AbilitiesClearCache` 在 [abilities.go L69](file://internal/app/abilities.go#L69) 调用 `Keys`，目标定义见 [redis.go L287](file://internal/redisclient/redis.go#L287)。
- E12 · `RouteUseAbilities` 在 [abilities.go L82](file://internal/app/abilities.go#L82) 调用 `SettingGet`，目标定义见 [settings.go L15](file://internal/app/settings.go#L15)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `fingerprintOf` 在 [main.go L77](file://cmd/backfillsession/main.go#L77) 判断 `payloadPath == ""`。该分支执行 `return "", 0`，见 [main.go L78](file://cmd/backfillsession/main.go#L78)。
- `AbilitiesLookup` 在 [abilities.go L21](file://internal/app/abilities.go#L21) 判断 `model == ""`。该分支执行 `return nil`，见 [abilities.go L22](file://internal/app/abilities.go#L22)。
- `AbilitiesSelfHeal` 在 [abilities_selfheal.go L33](file://internal/app/abilities_selfheal.go#L33) 判断 `a.DB == nil || !a.RouteUseAbilities()`。该分支执行 `return 0`，见 [abilities_selfheal.go L34](file://internal/app/abilities_selfheal.go#L34)。
- `AbilitiesWeightMisconfig` 在 [abilities_weight_cleanup.go L45](file://internal/app/abilities_weight_cleanup.go#L45) 判断 `a.DB == nil`。该分支执行 `return nil`，见 [abilities_weight_cleanup.go L46](file://internal/app/abilities_weight_cleanup.go#L46)。
- `AccountProxyMap` 在 [account_proxy.go L33](file://internal/app/account_proxy.go#L33) 判断 `raw == ""`。该分支执行 `return out`，见 [account_proxy.go L34](file://internal/app/account_proxy.go#L34)。
- `isAliyunEdgeIP` 在 [aliyun_edge.go L128](file://internal/app/aliyun_edge.go#L128) 判断 `parsed == nil`。该分支执行 `return false`，见 [aliyun_edge.go L129](file://internal/app/aliyun_edge.go#L129)。
- `AnnouncementList` 在 [announcement.go L74](file://internal/app/announcement.go#L74) 判断 `a.DB == nil`。该分支执行 `return nil, nil`，见 [announcement.go L75](file://internal/app/announcement.go#L75)。
- `announceCached` 在 [announcement_cache.go L96](file://internal/app/announcement_cache.go#L96) 判断 `err != nil`。该分支执行 `return items, err`，见 [announcement_cache.go L98](file://internal/app/announcement_cache.go#L98)。
- `announceInvalidatePending` 在 [announcement_retry.go L23](file://internal/app/announcement_retry.go#L23) 判断 `cacheKey == ""`。该分支执行 `return`，见 [announcement_retry.go L24](file://internal/app/announcement_retry.go#L24)。
- `AnthropicTextOf` 在 [anthropic.go L41](file://internal/app/anthropic.go#L41) 判断 `content == nil`。该分支执行 `return ""`，见 [anthropic.go L42](file://internal/app/anthropic.go#L42)。
- `AnthropicEstimateTokens` 在 [anthropic_count.go L16](file://internal/app/anthropic_count.go#L16) 判断 `text == ""`。该分支执行 `return 0`，见 [anthropic_count.go L17](file://internal/app/anthropic_count.go#L17)。
- `AnthropicContentToChat` 在 [anthropic_request_in.go L57](file://internal/app/anthropic_request_in.go#L57) 判断 `!ok`。该分支执行 `return AnthropicTextOf(content), nil, nil`，见 [anthropic_request_in.go L58](file://internal/app/anthropic_request_in.go#L58)。


**章节来源** [main.go L20](file://cmd/aiapigo/main.go#L20)、[main.go L17](file://cmd/backfillsession/main.go#L17)、[main.go L38](file://tools/riskctl/main.go#L38)

## 依赖分析

实际读到 67 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `aiapigo/internal/app` — [main.go](file://cmd/aiapigo/main.go)
- `aiapigo/internal/app/usergrant` — [autoorder.go](file://internal/app/autoorder.go)
- `aiapigo/internal/config` — [install_cmd.go](file://cmd/aiapigo/install_cmd.go)
- `aiapigo/internal/httpsrv` — [main.go](file://cmd/aiapigo/main.go)
- `aiapigo/internal/install` — [install_cmd.go](file://cmd/aiapigo/install_cmd.go)
- `aiapigo/internal/mydb` — [app.go](file://internal/app/app.go)
- `aiapigo/internal/password` — [maintenance.go](file://cmd/aiapigo/maintenance.go)
- `aiapigo/internal/redisclient` — [app.go](file://internal/app/app.go)
- `aiapigo/internal/risk` — [app.go](file://internal/app/app.go)
- `bufio` — [import_budget.go](file://internal/app/import_budget.go)
- `bytes` — [anthropic_stream_out.go](file://internal/app/anthropic_stream_out.go)
- `compress/gzip` — [payload.go](file://internal/app/payload.go)


**章节来源** [main.go](file://cmd/aiapigo/main.go)、[autoorder.go](file://internal/app/autoorder.go)、[install_cmd.go](file://cmd/aiapigo/install_cmd.go)

## 性能考虑

在本范围发出的调用边中，`apiErr` 被指向 736 次，定义见 [userapi_throttle.go L31](file://internal/httpsrv/userapi_throttle.go#L31)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [userapi_throttle.go L31](file://internal/httpsrv/userapi_throttle.go#L31)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [404.html](file://404.html)、[README.md](file://README.md)、[install_cmd.go](file://cmd/aiapigo/install_cmd.go)
