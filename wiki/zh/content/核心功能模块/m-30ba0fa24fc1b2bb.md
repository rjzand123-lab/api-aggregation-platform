# `internal/app · 24`

<cite>
**本文引用的文件**

- [migrate_tierplans.go](file://internal/app/migrate_tierplans.go)
- [migrate_tierrelay.go](file://internal/app/migrate_tierrelay.go)
- [migrate_tokenunit.go](file://internal/app/migrate_tokenunit.go)
- [migrate_userauth.go](file://internal/app/migrate_userauth.go)
- [migrate_usertier.go](file://internal/app/migrate_usertier.go)
- [migrate_usertier_level1.go](file://internal/app/migrate_usertier_level1.go)
- [migrate_valley_products.go](file://internal/app/migrate_valley_products.go)
- [mihomo.go](file://internal/app/mihomo.go)
- [model_alias.go](file://internal/app/model_alias.go)
- [model_alias_config.go](file://internal/app/model_alias_config.go)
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

`internal/app · 24` 覆盖 12 个文件，共 1422 行，其中按路径识别的测试文件有 2 个。文件类型分布为 go 12 个。图谱记录了 33 个符号定义和 102 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [migrate_tierplans.go](file://internal/app/migrate_tierplans.go)、[migrate_tierrelay.go](file://internal/app/migrate_tierrelay.go)、[migrate_tokenunit.go](file://internal/app/migrate_tokenunit.go)

## 核心组件

### 文件自述（首行摘录）

- [migrate_tierplans.go L1](file://internal/app/migrate_tierplans.go#L1) · `档位月卡表建表语句（user_tier_plans，2026-12-05）。`
- [migrate_tierrelay.go L1](file://internal/app/migrate_tierrelay.go#L1) · `源档位「反代」并入最高档的数据迁移（2026-12-03）。`
- [migrate_tokenunit.go L1](file://internal/app/migrate_tokenunit.go#L1) · `额度单位从「计费 token」改为「原始 token」的数据迁移（2026-12-07）。`
- [migrate_userauth.go L1](file://internal/app/migrate_userauth.go#L1) · `本地用户系统（对齐 88 认证平台接口）的增量迁移：验证码、访问令牌、应用密钥三张表与用户状态列。`
- [migrate_usertier.go L1](file://internal/app/migrate_usertier.go#L1) · `用户「可建密钥档位」独立列（2026-12-08）。`
- [migrate_usertier_level1.go L1](file://internal/app/migrate_usertier_level1.go#L1) · `用户等级恒定为一 + 回填「可建密钥档位」（2026-12-08）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [migrate_tierplans.go](file://internal/app/migrate_tierplans.go) | go · 45 | 未抽取到符号，按文件查看 |
| [migrate_tierrelay.go](file://internal/app/migrate_tierrelay.go) | go · 50 | `MigrateTierRelayToMax` [migrate_tierrelay.go L32](file://internal/app/migrate_tierrelay.go#L32) |
| [migrate_tokenunit.go](file://internal/app/migrate_tokenunit.go) | go · 128 | `MigrateTokenUnitToRaw` [migrate_tokenunit.go L78](file://internal/app/migrate_tokenunit.go#L78) |
| [migrate_userauth.go](file://internal/app/migrate_userauth.go) | go · 100 | `init` [migrate_userauth.go L97](file://internal/app/migrate_userauth.go#L97) |
| [migrate_usertier.go](file://internal/app/migrate_usertier.go) | go · 47 | `init` [migrate_usertier.go L45](file://internal/app/migrate_usertier.go#L45) |
| [migrate_usertier_level1.go](file://internal/app/migrate_usertier_level1.go) | go · 78 | `MigrateUserTierLevel` [migrate_usertier_level1.go L60](file://internal/app/migrate_usertier_level1.go#L60) |
| [migrate_valley_products.go](file://internal/app/migrate_valley_products.go) | go · 162 | `MigrateValleyProducts` [migrate_valley_products.go L22](file://internal/app/migrate_valley_products.go#L22)、`valleyMarkDone` [migrate_valley_products.go L125](file://internal/app/migrate_valley_products.go#L125)、`insertVersionIntoName` [migrate_valley_products.go L137](file://internal/app/migrate_valley_products.go#L137)、`valleyRemarkOf` [migrate_valley_products.go L153](file://internal/app/migrate_valley_products.go#L153) |
| [migrate_valley_products_db_test.go](file://internal/app/migrate_valley_products_db_test.go)（测试） | go · 105 | `TestMigrateValleyProducts` [migrate_valley_products_db_test.go L22](file://internal/app/migrate_valley_products_db_test.go#L22) |
| [migrate_valley_products_test.go](file://internal/app/migrate_valley_products_test.go)（测试） | go · 91 | `TestInsertVersionIntoName` [migrate_valley_products_test.go L7](file://internal/app/migrate_valley_products_test.go#L7)、`TestValleyRemarkOf` [migrate_valley_products_test.go L21](file://internal/app/migrate_valley_products_test.go#L21)、`TestApplyPlanVersionToRemark` [migrate_valley_products_test.go L36](file://internal/app/migrate_valley_products_test.go#L36)、`TestApplyPlanVersionToRemarkSwitches` [migrate_valley_products_test.go L68](file://internal/app/migrate_valley_products_test.go#L68) |
| [mihomo.go](file://internal/app/mihomo.go) | go · 345 | `ProxyMihomoDir` [mihomo.go L32](file://internal/app/mihomo.go#L32)、`MihomoKeepAlive` [mihomo.go L42](file://internal/app/mihomo.go#L42)、`mihomoStart` [mihomo.go L86](file://internal/app/mihomo.go#L86)、`mihomoStop` [mihomo.go L129](file://internal/app/mihomo.go#L129) |
| [model_alias.go](file://internal/app/model_alias.go) | go · 148 | `SourceAliasMap` [model_alias.go L40](file://internal/app/model_alias.go#L40)、`SourceModelByAlias` [model_alias.go L72](file://internal/app/model_alias.go#L72)、`SourceDeclaresRealModel` [model_alias.go L99](file://internal/app/model_alias.go#L99)、`SourceRequestModelName` [model_alias.go L120](file://internal/app/model_alias.go#L120) |
| [model_alias_config.go](file://internal/app/model_alias_config.go) | go · 123 | `AbilitiesWithAliases` [model_alias_config.go L18](file://internal/app/model_alias_config.go#L18)、`AliasAffectsRouting` [model_alias_config.go L49](file://internal/app/model_alias_config.go#L49)、`NormalizeAliasMap` [model_alias_config.go L67](file://internal/app/model_alias_config.go#L67)、`SourceAliasConflicts` [model_alias_config.go L108](file://internal/app/model_alias_config.go#L108) |


**章节来源** [migrate_tierplans.go L1](file://internal/app/migrate_tierplans.go#L1)、[migrate_tierrelay.go L1](file://internal/app/migrate_tierrelay.go#L1)、[migrate_tokenunit.go L1](file://internal/app/migrate_tokenunit.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["MigrateTierRelayToMax · migrate_tierrelay.go L32"]
 N2["SettingGet · settings.go L15"]
 N1 -->|L34| N2
 N3["MigrateTokenUnitToRaw · migrate_tokenunit.go L78"]
 N4["Exec · mydb.go L136"]
 N3 -->|L90| N4
 N5["MigrateUserTierLevel · migrate_usertier_level1.go L60"]
 N6["SettingPut · settings.go L46"]
 N5 -->|L74| N6
 N7["MigrateValleyProducts · migrate_valley_products.go L22"]
 N8["Query · mydb.go L106"]
 N7 -->|L29| N8
 N9["MihomoKeepAlive · mihomo.go L42"]
 N10["ProxyMihomoDir · mihomo.go L32"]
 N9 -->|L48| N10
 N11["mihomoStart · mihomo.go L86"]
 N12["ProxyMihomoRunning · proxy.go L38"]
 N11 -->|L118| N12
 N13["MihomoRegenerateConfig · mihomo.go L183"]
 N14["mihomoSubURLs · mihomo.go L234"]
 N13 -->|L186| N14
 N15["SourceAliasMap · model_alias.go L40"]
 N16["strOf · tiers.go L153"]
 N15 -->|L44| N16
```

**图表来源** [migrate_tierrelay.go L34](file://internal/app/migrate_tierrelay.go#L34)、[migrate_tokenunit.go L90](file://internal/app/migrate_tokenunit.go#L90)、[migrate_usertier_level1.go L74](file://internal/app/migrate_usertier_level1.go#L74)、[migrate_valley_products.go L29](file://internal/app/migrate_valley_products.go#L29)、[mihomo.go L48](file://internal/app/mihomo.go#L48)、[mihomo.go L118](file://internal/app/mihomo.go#L118)、[mihomo.go L186](file://internal/app/mihomo.go#L186)、[model_alias.go L44](file://internal/app/model_alias.go#L44)


**章节来源** [migrate_tierrelay.go L34](file://internal/app/migrate_tierrelay.go#L34)、[migrate_tokenunit.go L90](file://internal/app/migrate_tokenunit.go#L90)、[migrate_usertier_level1.go L74](file://internal/app/migrate_usertier_level1.go#L74)

## 详细分析

从本组文件可追踪到 11 个其他分组，另有 32 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `MigrateValleyProducts` 到 `Exec`

1. `MigrateValleyProducts` [migrate_valley_products.go L22](file://internal/app/migrate_valley_products.go#L22)。接收者 `*App`。签名 `func() (bool, int64, error)`。调用位于 `len(seeds) == 0` 成立的分支 [migrate_valley_products.go L89](file://internal/app/migrate_valley_products.go#L89)。调用见 `return true, 0, a.valleyMarkDone()`。局部判断 `a.DB == nil` [migrate_valley_products.go L26](file://internal/app/migrate_valley_products.go#L26)，成立时执行 `return false, 0, nil` [migrate_valley_products.go L27](file://internal/app/migrate_valley_products.go#L27)。
2. `valleyMarkDone` [migrate_valley_products.go L125](file://internal/app/migrate_valley_products.go#L125)。接收者 `*App`。签名 `func() error`。调用 `a.DB.Exec`。末尾为 `return err` [migrate_valley_products.go L129](file://internal/app/migrate_valley_products.go#L129)。
3. `Exec` [mydb.go L136](file://internal/mydb/mydb.go#L136)。目标定义位于本组之外。
- **变更影响** 若调整 `Exec`，还需检查 `MigrateTierRelayToMax` 在 [migrate_tierrelay.go L42](file://internal/app/migrate_tierrelay.go#L42) 的调用。

```mermaid
flowchart TD
 F0["MigrateValleyProducts · migrate_valley_products.go L22"]
 F0 -->|调用 L90| F1["valleyMarkDone · migrate_valley_products.go L125"]
 F1 -->|调用 L126| F2["Exec · mydb.go L136"]
```

**图表来源** [migrate_valley_products.go L90](file://internal/app/migrate_valley_products.go#L90)、[migrate_valley_products.go L126](file://internal/app/migrate_valley_products.go#L126)

- E1 · `MigrateTierRelayToMax` 在 [migrate_tierrelay.go L34](file://internal/app/migrate_tierrelay.go#L34) 调用 `SettingGet`，目标定义见 [settings.go L15](file://internal/app/settings.go#L15)。
- E2 · `MigrateTokenUnitToRaw` 在 [migrate_tokenunit.go L90](file://internal/app/migrate_tokenunit.go#L90) 调用 `Exec`，目标定义见 [mydb.go L136](file://internal/mydb/mydb.go#L136)。
- E3 · `MigrateUserTierLevel` 在 [migrate_usertier_level1.go L74](file://internal/app/migrate_usertier_level1.go#L74) 调用 `SettingPut`，目标定义见 [settings.go L46](file://internal/app/settings.go#L46)。
- E4 · `MigrateValleyProducts` 在 [migrate_valley_products.go L29](file://internal/app/migrate_valley_products.go#L29) 调用 `Query`，目标定义见 [mydb.go L106](file://internal/mydb/mydb.go#L106)。
- E5 · `MihomoKeepAlive` 在 [mihomo.go L48](file://internal/app/mihomo.go#L48) 调用 `ProxyMihomoDir`，目标定义见 [mihomo.go L32](file://internal/app/mihomo.go#L32)。
- E6 · `mihomoStart` 在 [mihomo.go L118](file://internal/app/mihomo.go#L118) 调用 `ProxyMihomoRunning`，目标定义见 [proxy.go L38](file://internal/app/proxy.go#L38)。
- E7 · `MihomoRegenerateConfig` 在 [mihomo.go L186](file://internal/app/mihomo.go#L186) 调用 `mihomoSubURLs`，目标定义见 [mihomo.go L234](file://internal/app/mihomo.go#L234)。
- E8 · `SourceAliasMap` 在 [model_alias.go L44](file://internal/app/model_alias.go#L44) 调用 `strOf`，目标定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。
- E9 · `SourceModelByAlias` 在 [model_alias.go L73](file://internal/app/model_alias.go#L73) 调用 `SourceAliasMap`，目标定义见 [model_alias.go L40](file://internal/app/model_alias.go#L40)。
- E10 · `SourceDeclaresRealModel` 在 [model_alias.go L105](file://internal/app/model_alias.go#L105) 调用 `jsonStrings`，目标定义见 [app.go L211](file://internal/app/app.go#L211)。
- E11 · `SourceRequestModelName` 在 [model_alias.go L121](file://internal/app/model_alias.go#L121) 调用 `SourceDeclaresRealModel`，目标定义见 [model_alias.go L99](file://internal/app/model_alias.go#L99)。
- E12 · `NormalizeAliasMap` 在 [model_alias_config.go L80](file://internal/app/model_alias_config.go#L80) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `MigrateTierRelayToMax` 在 [migrate_tierrelay.go L43](file://internal/app/migrate_tierrelay.go#L43) 判断 `err != nil`。该分支执行 `return true, 0, err`，见 [migrate_tierrelay.go L44](file://internal/app/migrate_tierrelay.go#L44)。
- `MigrateTokenUnitToRaw` 在 [migrate_tokenunit.go L83](file://internal/app/migrate_tokenunit.go#L83) 判断 `a.DB == nil`。该分支执行 `return false, 0, nil`，见 [migrate_tokenunit.go L84](file://internal/app/migrate_tokenunit.go#L84)。
- `MigrateUserTierLevel` 在 [migrate_usertier_level1.go L66](file://internal/app/migrate_usertier_level1.go#L66) 判断 `err != nil`。该分支执行 `return true, 0, err`，见 [migrate_usertier_level1.go L67](file://internal/app/migrate_usertier_level1.go#L67)。
- `MigrateValleyProducts` 在 [migrate_valley_products.go L26](file://internal/app/migrate_valley_products.go#L26) 判断 `a.DB == nil`。该分支执行 `return false, 0, nil`，见 [migrate_valley_products.go L27](file://internal/app/migrate_valley_products.go#L27)。
- `MihomoKeepAlive` 在 [mihomo.go L43](file://internal/app/mihomo.go#L43) 判断 `!mihomoManageMu.TryLock()`。该分支执行 `return`，见 [mihomo.go L44](file://internal/app/mihomo.go#L44)。
- `SourceAliasMap` 在 [model_alias.go L41](file://internal/app/model_alias.go#L41) 判断 `src == nil`。该分支执行 `return nil`，见 [model_alias.go L42](file://internal/app/model_alias.go#L42)。
- `AbilitiesWithAliases` 在 [model_alias_config.go L19](file://internal/app/model_alias_config.go#L19) 判断 `len(aliases) == 0`。该分支执行 `return models`，见 [model_alias_config.go L20](file://internal/app/model_alias_config.go#L20)。
- `MigrateTokenUnitToRaw` 在 [migrate_tokenunit.go L104](file://internal/app/migrate_tokenunit.go#L104) 判断 `err != nil`。该分支执行 `return true, 0, err`，见 [migrate_tokenunit.go L105](file://internal/app/migrate_tokenunit.go#L105)。
- `MigrateValleyProducts` 在 [migrate_valley_products.go L32](file://internal/app/migrate_valley_products.go#L32) 判断 `err != nil`。该分支执行 `return true, 0, err`，见 [migrate_valley_products.go L33](file://internal/app/migrate_valley_products.go#L33)。
- `MihomoKeepAlive` 在 [mihomo.go L74](file://internal/app/mihomo.go#L74) 判断 `ProxyMihomoRunning()`。该分支执行 `return`，见 [mihomo.go L75](file://internal/app/mihomo.go#L75)。
- `SourceAliasMap` 在 [model_alias.go L49](file://internal/app/model_alias.go#L49) 判断 `len(m) == 0`。该分支执行 `return nil`，见 [model_alias.go L50](file://internal/app/model_alias.go#L50)。
- `AliasAffectsRouting` 在 [model_alias_config.go L51](file://internal/app/model_alias_config.go#L51) 判断 `len(oldMap) != len(newAliases)`。该分支执行 `return true`，见 [model_alias_config.go L52](file://internal/app/model_alias_config.go#L52)。


**章节来源** [migrate_valley_products.go L22](file://internal/app/migrate_valley_products.go#L22)、[mydb.go L136](file://internal/mydb/mydb.go#L136)、[migrate_tierrelay.go L42](file://internal/app/migrate_tierrelay.go#L42)

## 依赖分析

实际读到 19 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `crypto/tls` — [mihomo.go](file://internal/app/mihomo.go)
- `encoding/json` — [mihomo.go](file://internal/app/mihomo.go)
- `fmt` — [migrate_valley_products_db_test.go](file://internal/app/migrate_valley_products_db_test.go)
- `io` — [mihomo.go](file://internal/app/mihomo.go)
- `log` — [migrate_valley_products.go](file://internal/app/migrate_valley_products.go)
- `math` — [migrate_valley_products.go](file://internal/app/migrate_valley_products.go)
- `net` — [mihomo.go](file://internal/app/mihomo.go)
- `net/http` — [mihomo.go](file://internal/app/mihomo.go)
- `net/url` — [mihomo.go](file://internal/app/mihomo.go)
- `os` — [mihomo.go](file://internal/app/mihomo.go)
- `os/exec` — [mihomo.go](file://internal/app/mihomo.go)
- `path/filepath` — [mihomo.go](file://internal/app/mihomo.go)

### 来自其他分组的调用

- I1 · `AbilitiesRebuild` 在 [abilities.go L121](file://internal/app/abilities.go#L121) 调用 `SourceAliasMap`，目标定义见 [model_alias.go L40](file://internal/app/model_alias.go#L40)。
- I2 · `AbilitiesRebuild` 在 [abilities.go L121](file://internal/app/abilities.go#L121) 调用 `AbilitiesWithAliases`，目标定义见 [model_alias_config.go L18](file://internal/app/model_alias_config.go#L18)。
- I3 · `TestAbilitiesWithAliases_AliasIncluded` 在 [abilities_test.go L43](file://internal/app/abilities_test.go#L43) 调用 `AbilitiesWithAliases`，目标定义见 [model_alias_config.go L18](file://internal/app/model_alias_config.go#L18)。
- I4 · `TestAbilitiesWithAliases_NoAliasUnchanged` 在 [abilities_test.go L64](file://internal/app/abilities_test.go#L64) 调用 `AbilitiesWithAliases`，目标定义见 [model_alias_config.go L18](file://internal/app/model_alias_config.go#L18)。
- I5 · `syncAccountProxyToMihomo` 在 [account_proxy.go L76](file://internal/app/account_proxy.go#L76) 调用 `ProxyMihomoDir`，目标定义见 [mihomo.go L32](file://internal/app/mihomo.go#L32)。
- I6 · `RunMigrations` 在 [migrate.go L309](file://internal/app/migrate.go#L309) 调用 `MigrateTokenUnitToRaw`，目标定义见 [migrate_tokenunit.go L78](file://internal/app/migrate_tokenunit.go#L78)。


**章节来源** [mihomo.go](file://internal/app/mihomo.go)、[migrate_valley_products_db_test.go](file://internal/app/migrate_valley_products_db_test.go)、[migrate_valley_products.go](file://internal/app/migrate_valley_products.go)

## 性能考虑

在本范围发出的调用边中，`PlanVersionOfRemark` 被指向 11 次，定义见 [planversion.go L70](file://internal/app/planversion.go#L70)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [planversion.go L70](file://internal/app/planversion.go#L70)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [migrate_tierplans.go](file://internal/app/migrate_tierplans.go)、[migrate_tierrelay.go](file://internal/app/migrate_tierrelay.go)、[migrate_tokenunit.go](file://internal/app/migrate_tokenunit.go)
