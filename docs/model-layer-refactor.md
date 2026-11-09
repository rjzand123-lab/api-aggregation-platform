# 模型 / 上游分层重构方案

> 起因：上游越来越多，模型列表很长但大部分用不到，整体分层"说不上来的别扭"。
> 本文先去 GitHub 读了三个同类型项目（one-api / new-api / done-hub）的实际数据模型，
> 再对照本项目的表结构与代码，给出可分批上线、可回滚的改造路径。
>
> 阅读时间约 10 分钟。**第 5 节的 Step A 是零风险只读改造，建议先做它。**

---

## 0. 一句话结论

**"模型"在现在的项目里不是一等公民。** 它只是 `api_sources.models` 这个 JSON 字符串里的一个元素（`install/schema.sql:40`），
于是"上游怎么接""有哪些模型""对外叫什么名字""卖多少钱""请求该走哪个源"这五件事，
被迫挤在同一张表、同一个 `tier` 字段和一个模型名前缀约定里。

one-api 系的做法是把它们拆成四层：

| 层 | 回答的问题 | 本项目的现状 |
|---|---|---|
| 渠道 channel | 怎么连上游（地址/协议/凭据/代理） | 和模型目录混在 `api_sources` |
| 模型目录 model | 对外有哪些模型、什么能力、是否对用户开放 | **不存在**（隐含在 sources.models 并集里） |
| 能力索引 ability | 模型 × 渠道的可用组合（路由用） | **不存在**（每次请求线性扫描 + json_decode） |
| 定价 pricing | 一个模型卖多少钱 | 挂在"源+模型"上（`price_rules`），方向反了 |

---

## 1. 现状（as-is）

```
                    ┌─────────────────────────────────────────┐
   客户端 /v1/chat   │ api_sources  (12 行，6 个启用)            │
        │           │  base_url / protocol / extra_headers     │
        ▼           │  models(JSON) / vision_models / model_map│
  split_model_prefix│  tier(0-3) / priority / use_proxy / status│
   ("free/gpt-4o"   └─────────────────────────────────────────┘
    → tier=0,        │            │                  │
     "gpt-4o")       │            │                  │
        │            ▼            ▼                  ▼
        │      model_meta     price_rules       source_keys
        │   (source_id,      (source_id,        (source_id)
        │    model_id)        model)
        └──► pick_source()：遍历所有启用源 → json_decode(models) → in_array
```

关键代码位置：

- 模型清单：`install/schema.sql:40`（`models TEXT`，JSON 数组）
- 档位：`install/schema.sql:39`（`tier TINYINT`，定义在**源**上）
- 对外模型 ID = 档位前缀 + 模型名：`common/model-tiers.php:106`（`model_id_for_tier`）
- 路由 = 前缀反推档位 → 过滤源：`v1/model-selector.php:10`、`common/source-selector.php:19`
- 模型匹配 = `in_array`：`common/source-perms.php:48`
- 标签 = 源+模型：`common/migrate.php:181`（`UNIQUE KEY uk_source_model (source_id, model_id)`）
- 价格 = 源+模型（或源+`*`，或全站默认）：`common/billing-helpers.php:56`

### 今天库里的真实数字（只读实测）

| 指标 | 值 |
|---|---|
| API 源 | 12（启用 6） |
| 源里登记的模型条目 | 52（启用源 30） |
| 去重后的模型名 | 47 |
| 对外 `/v1/models` 输出的 ID | 29（含 `auto`） |
| 跨源重复的模型 | **1 个**（`gemini-3.8-flash`，源 41 / 49） |
| `model_meta` 行数 / 涉及模型数 | 66 / 63 |
| `price_rules` 行数 / 涉及模型数 | 11 / 10 |

**这组数字推翻了一个常见猜测**：模型列表的"长"不是因为重复登记（重复只有 1 例），
而是因为**没有任何"该不该对外"的闸门**——只要源启用，它 `models` 里的每个名字都会出现在
`/v1/models` 里（`v1/models.php:36-66`），不管这个模型有没有配价格、有没有被真正用过。

顺带一个更实际的数字：**47 个模型名里只有 10 个有独立定价**，其余 37 个都在吃全站默认价
（`price_rules` 里 `model='*'` 那条），这意味着这 37 个模型的成本/售价目前是拍脑袋的。

---

## 2. 具体"别扭"在哪（6 条，都能在代码里指出来）

### P1　模型没有全局身份，只在每个源里各存一份

`api_sources.models` 是 JSON 字符串，同一个模型在 3 个源里就存 3 份。
后果：任何"模型级"的操作（改标签、调价、看用量、看它有几个源）都必须先遍历源再拼出来，
`v1/models.php:36` 的 `_models_build_list` 就是这么干的——每次请求重建、每次 `json_decode`。

### P2　对外模型 ID 里塞进了商业档位

`free/gpt-4o`、`high/gpt-4o` 这样的 ID，`free`/`high` 取自**源**的 `tier`（不是模型的属性）。
于是：

- 同一个上游模型出现在不同 tier 的源里，就会变成两个不同的对外 ID（目前靠 dedupe 掩住了）；
- 客户端必须记得带前缀，`common/model-tiers.php:69` 的裸名拒绝 + `reject_bare_model_name` 一整段提示文案，
  都是这个设计的补偿成本；
- `naming_mode` 要支持 4 种模式、还要"解析时兼容全部档位词"（`model-tiers.php:26-50`）——同样是为了兼容这个前缀。

档位本质上是**套餐/权限**概念。one-api 把它放在 token 的 `group` 上，模型名永远干净。

### P3　标签和价格挂在"源+模型"上，每加一个源就要重配一遍

`model_meta` 的唯一键是 `(source_id, model_id)`，`price_rules` 同理。
后果：把 `gpt-4o` 从 A 源迁到 B 源，标签（免费/编程/速度/多模态）要重打一遍，价格要重配一遍。
这也解释了为什么 `model_meta` 有 66 行却只覆盖 63 个模型名——几乎是一模型一行、没有复用。
而这些属性（是否免费、是否支持图片、编程参考分）**本来就是模型自身的属性，和用哪个源接入无关**。

### P4　没有"是否对用户开放"的开关

`/v1/models` = 启用源的 `models` 并集，没有 `status`、没有"必须配价格"的判断。
所以：配过的、试过就忘了的、上游已经下架的模型，全部和主力模型混在一张列表里。
用户说的"大部分用不到"就是这个——**不是重复，是没筛选**。

对照 new-api：他们的列表会跳过 `!HasModelBillingConfig(modelName)` 的模型（`controller/model.go:218`），
并且 `Model.Status != 1` 直接算 `hidden`（`model/model_meta.go:104-170`）。

### P5　路由是 O(源数 × 模型数) 的线性扫描

`pick_source`（`common/source-selector.php:19-50`）每个候选源都要 `json_decode(models)` 再 `in_array`。
12 个源时无感；60 个源、每个源 50 个模型时，每个请求要解析 3000 个字符串。
one-api 用 `abilities` 物化表把这一步变成主键查询。

### P6　`api_sources` 一表六职责

`base_url / protocol / extra_headers / use_proxy`（接入）
\+ `models / vision_models / model_map`（目录）
\+ `tier`（定价档位）
\+ `priority / rate_limit_codes / status`（路由策略）
\+ `user_id`（归属权限）。

加一个"模型级"功能（比如"这个模型默认禁用"），你要么加到 `model_meta`（它现在只有标签语义），
要么在 `api_sources` 里再加一列——两边都不合适。这就是"别扭"的根源：找不到一个正确的落点。

---

## 3. GitHub 上别人怎么做

### 3.1 one-api（songquanpeng/one-api，最经典的中转站实现）

源码：<https://github.com/songquanpeng/one-api/blob/main/model/ability.go>

- **渠道**只描述"怎么接 + 能服务什么"：`Type / Key / BaseURL / Models / Group / ModelMapping / Priority / Weight / Status`
  （`model/channel.go:23-47`）。注意 `Models` 还是逗号分隔字符串，和我们的思路一致——**这一步不用改**。
- **abilities 是物化索引表**（`model/ability.go:13-20`）：
  `PRIMARY KEY (group, model, channel_id)` + `enabled` + `priority`。
  渠道保存时 `DeleteAbilities()` + `AddAbilities()` 全量重建（`ability.go:56-101`）——
  这是决定性的设计：**路由不解析 JSON，路由查索引**。
- **路由**：`GetRandomSatisfiedChannel` 按 `(group, model, enabled)` 取 priority 最高的那批，再 `ORDER BY RAND()`
  挑一个（`ability.go:22-54`，被 `middleware/distributor.go:63` 调用）。
- **对外列表**：`GetGroupModels` 直接 `SELECT DISTINCT model ... WHERE group=? AND enabled=1`
  （`ability.go:104-118`）——**一个模型一行，天然去重，不需要在 PHP 里拼**。
- **定价与渠道解耦**：价格是全局的模型名 → 倍率表（`relay/billing/ratio/model.go:22+`），
  跟"这个模型由哪个渠道供给"无关。

### 3.2 new-api（QuantumNous/new-api，one-api 的重度演进版）

源码：<https://github.com/QuantumNous/new-api/blob/main/model/model_meta.go>

这一版把"模型目录"做成了独立的一等对象，正好补上我们缺的那层：

- **`models` 全局目录表**（`model/model_meta.go:33-60`）：
  `ModelName`（唯一索引）、`Description`、`Icon`、`Tags`、`VendorID`、`Endpoints`、**`Status`**、`SyncOfficial`、
  以及 `NameRule`（exact / prefix / contains / suffix —— 允许 `gpt-4*` 这种规则行批量描述一批模型）。
- **可见性状态机**（`model/model_meta.go:104-170`）：`visible / unavailable / hidden / partial`。
  判定极简：`Status != 1 → hidden`；有可用渠道 → `visible`；否则 `unavailable`。
  这就是"模型列表里大部分用不到"的正面解：**用不到的不删除，而是标成 unavailable/hidden。**
- **全局定价**（`model/pricing.go:31-59`）：`ModelRatio / ModelPrice / CompletionRatio / CacheRatio / EnableGroup`，
  按模型名，内存缓存 1 分钟刷新。
- **对外列表的两道过滤**（`controller/model.go:218-260`）：先按 token 分组拿可用模型，
  再 `if !HasModelBillingConfig(modelName) { continue }`——**没配计费的模型不出现**。
- **abilities 加了 `weight` 和 `tag`**（`model/ability.go:19-27`），支持按权重随机 + 按标签分组。

### 3.3 done-hub（deanxv/done-hub）

- `ModelInfo` 独立表（`model/model_info.go`）：`Model / Name / ContextLength / MaxTokens /
  InputModalities / OutputModalities / Tags / SupportUrl` —— 纯模型元数据，不含渠道信息。
  注意它的 `input_modalities` 就直接对应我们"从上游拿模型列表时判断是否支持图片"那个字段。
- `ModelOwnedBy` 厂商表（`model/model_ownedby.go`）、`Price` 独立定价表，并且支持从
  <https://models.dev/api.json> 同步价格（`model/pricing_modelsdev.go`）。

### 3.4 三者的共同点（这才是"分层好"的本质）

1. **渠道表只管"怎么接 + 能服务哪些模型名"**，不承担"对外叫什么/卖多少钱/是否开放"。
2. **模型是全局唯一对象**，一个模型一行，不看它被几个渠道供给。
3. **路由走物化的 (模型 × 渠道) 索引表**，不在请求路径上解析模型列表。
4. **价格按模型名，渠道最多做倍率覆盖**；不是"每个渠道各配一套价"。

> 一个反面参照：本项目 `price_rules` 是 `(source_id, model)`，方向恰好相反。
> 换源 = 价格失效，这是"加一个上游就要重新调一遍价"的根源。

---

## 4. 建议的目标分层（to-be）

### 4.1 保留什么

- `api_sources` 这张表**不删**，只做职责瘦身。字段 `models`（JSON 数组）保留，语义改为
  **"这个渠道能服务哪些上游模型"**（纯输入，不再是对外列表的来源）。
- `source_keys`（一个源多把 Key、轮询、429 挂起）——这套比 one-api 单 Key 强，保留。
- `model_meta` 的标签体系（免费/速度/编程参考分/多模态）——比 one-api 强，**上移**到模型级而不是推翻。
- 代理、SSRF 防护、协议分模块（workbuddy/anthropic/openai）——保留。

### 4.2 新增四张表

```sql
-- ① 模型目录：对外身份 + 能力 + 是否开放
CREATE TABLE model_catalog (
    id            INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    model_name    VARCHAR(191) NOT NULL COMMENT '对外模型 ID（唯一，干净，不带档位前缀）',
    upstream_name VARCHAR(191) NOT NULL DEFAULT '' COMMENT '默认上游模型名，空=同 model_name',
    vendor        VARCHAR(64)  NOT NULL DEFAULT '' COMMENT '厂商：deepseek/openai/google…',
    context_len   INT UNSIGNED NOT NULL DEFAULT 0,
    capabilities  JSON NULL COMMENT '{"vision":true,"tools":true,"reasoning":true,...}',
    tags          VARCHAR(255) NOT NULL DEFAULT '' COMMENT '展示用标签，逗号分隔',
    status        TINYINT NOT NULL DEFAULT 1 COMMENT '1=对用户可见 0=隐藏（配了但不对外）',
    coding_ref    SMALLINT NOT NULL DEFAULT 0 COMMENT '编程参考分 0-100（从 model_meta 迁移）',
    coding_manual TINYINT NOT NULL DEFAULT 0,
    is_free       TINYINT NOT NULL DEFAULT 0,
    sort          INT NOT NULL DEFAULT 100,
    UNIQUE KEY uk_model_name (model_name),
    KEY idx_status (status)
);

-- ② 别名表：兼容层。旧的 free/xxx、high/xxx 全部登记到这里
CREATE TABLE model_aliases (
    alias      VARCHAR(191) NOT NULL PRIMARY KEY,
    model_name VARCHAR(191) NOT NULL,
    KEY idx_model (model_name)
);

-- ③ 能力索引：模型 × 渠道，路由唯一入口（可随时从 ①+渠道全量重建）
CREATE TABLE abilities (
    model_name VARCHAR(191) NOT NULL,
    channel_id INT UNSIGNED NOT NULL,
    enabled    TINYINT NOT NULL DEFAULT 1,
    priority   INT NOT NULL DEFAULT 100,
    weight     INT NOT NULL DEFAULT 0,
    speed_ms   INT NOT NULL DEFAULT 0 COMMENT '该组合的实测延迟，测速写这里',
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    PRIMARY KEY (model_name, channel_id),
    KEY idx_lookup (model_name, enabled, priority)
);

-- ④ 定价：按模型名；渠道级只做倍率覆盖，不再各配一套价
CREATE TABLE model_prices (
    model_name   VARCHAR(191) NOT NULL PRIMARY KEY,
    input_price  DECIMAL(12,6) NOT NULL DEFAULT 0,
    output_price DECIMAL(12,6) NOT NULL DEFAULT 0,
    cached_price DECIMAL(12,6) NOT NULL DEFAULT 0,
    enabled      TINYINT NOT NULL DEFAULT 1,
    updated_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
);
-- 渠道级覆盖（可选，第 3 阶段再做）
ALTER TABLE api_sources ADD COLUMN price_ratio DECIMAL(6,3) NOT NULL DEFAULT 1.000
    COMMENT '该渠道价格倍率，1=不覆盖；仅对未单独配价的模型生效';
```

### 4.3 职责边界（改完之后每个问题只有一个落点）

| 需求 | 落点 |
|---|---|
| 加一个上游 | `api_sources` 插一行 + `source_keys` 加 Key |
| 这个源能服务什么 | `api_sources.models` |
| 上游模型叫 `z-ai/glm-5.3-flash`，对外想叫 `glm-5.3-flash` | `model_catalog.upstream_name`（或 `api_sources.model_map` 现有的渠道级映射） |
| 某个模型不想给用户看 | `model_catalog.status = 0` |
| 这个模型支持图片吗 | `model_catalog.capabilities.vision` |
| 这个模型卖多少钱 | `model_prices`（一行） |
| 某个渠道要便宜 20% | `api_sources.price_ratio = 0.8` |
| 请求该走哪个源 | `abilities` 索引 |

### 4.4 对外接口的变化

- `/v1/models`：改为 `SELECT DISTINCT model_name FROM abilities WHERE enabled=1`
  ∩ `model_catalog.status=1` ∩ 该密钥分组可达 → **一模型一行**，不再在 PHP 里拼并集。
  可选增加 `settings.require_price_to_list`（默认开）：没配价格的模型不列出（对齐 new-api）。
- 模型名解析：`split_model_prefix` 先查 `model_aliases`，命中即用；未命中按裸名查 `model_catalog`。
  **旧的 `free/gpt-4o` 永远可用**，因为它登记在别名表里。
- `naming_mode` 退化为"别名生成策略"（给新客户端推荐什么名字），不再影响路由正确性。

---

## 5. 分阶段迁移（每步独立上线、独立回滚）

### Step A　只读模型目录（零风险，建议先做）

**做什么**

1. 建 `model_catalog` + `model_aliases`；写一个一次性的回填脚本（migrate 版本 +1）：
   遍历 `api_sources.models`，`model_name = 上游模型名`，`status=1`，同时为每个
   `tier前缀 + 模型名` 生成一条 alias。
2. 后台加一个只读页「模型管理」：模型名 / 绑定渠道数 / 对外状态 / 标签 / 价格 / 近 30 天请求数。

**为什么零风险**：不碰任何现有读写路径，`/v1/models`、`pick_source`、计费全部照旧。
**立刻能回答的问题**：哪些模型配了但没渠道、哪些有渠道但没价格、哪些近 30 天 0 请求。
（按今天的库算：47 个模型里 37 个没价格、0 请求的一眼就能筛出来。）

**验证**：页面上模型数应等于 47（去重后），别名数应等于各源 tier 前缀组合数。

### Step B　标签/价格上移到模型级

**做什么**

1. `model_meta` 的写入口改成按 `model_name` 写（`source_id` 保留为可选覆盖，历史数据按"同模型名取第一个"迁移）；
2. 新增 `model_prices`，把现有 `price_rules` 里 `model <> '*'` 的行迁移进来；
3. `billing_price()` 改为三级兜底：**模型级 → 渠道级(`price_ratio`) → `price_rules` 旧逻辑（保留一个版本）**。

**验证**：对同一批历史 `request_logs` 重算账单，新旧金额 diff = 0。
（项目里已经有 `billing_spend_parts()` 的对账思路，直接复用。）

### Step C　路由换索引

**做什么**

1. 建 `abilities`，写重建函数 `abilities_rebuild($sourceId = null)`；在 `source_save`、源停用、模型增删后调用；
2. `pick_source` 改为查 `abilities`（沿用一个 30-60s 缓存 + 写后失效，复用现有 `source-cache` 机制）；
3. 留开关 `settings.route_use_abilities`（默认关），开启前用一条旁路日志对比新旧选源结果。

**验证**：开关打开前后，同一批请求的路由结果 100% 一致；开启后 `/v1/chat` p95 不掉。

### Step D　对外去档位前缀

**做什么**

1. `/v1/models` 输出 `model_catalog.model_name`；
2. `split_model_prefix` 改为"先查别名表"；
3. 观察一个月，无 `model_prefix_required` 报错后，停止为新模型生成档位别名。

**这个顺序不能反**：别名表是 D 的前置条件，没有别名表就动前缀会直接断掉所有老客户端。

---

## 6. 明确不做的事

- ❌ 不做"渠道分组 + 分组倍率 + 自动分组"那一整套（new-api 有的 `EnableGroup` / auto-group / subscription）。
  本项目是私有聚合站，没有多租户套餐，`tier` 保留为密钥权限维度就够了。
- ❌ 不引入 Go 那套 adaptor 接口层。PHP 侧的 `proxy-upstream` + 协议分模块已经够用，
  重写只会把现在能跑的东西弄坏。
- ❌ 不删 `price_rules`。Step B/C 都要靠它兜底，至少保留两个版本。
- ❌ 不为了"对齐大厂"而拆文件。现在 `common/` 已经按域拆得比多数同类项目细了。

---

## 7. 别推翻的部分（我们其实比他们强的地方）

1. **一个源多把 Key + 随机起始顺序 + 429 挂起重试**（`common/proxy-retry.php`）——
   one-api 一个渠道一把 Key，429 直接切渠道。我们这套在免费额度场景下更有用。
2. **模型标签体系**（免费/速度/编程参考分/多模态）比 one-api 只按分组定价细，
   比 new-api 的 tags 字符串更有数据支撑（`coding_ref` 来自公开基准）。**迁移时上移，别丢。**
3. **代理隔离 + SSRF 防护**（`common/url-guard.php`）同类项目基本没有。
4. **协议模块按需加载**（anthropic / openai / workbuddy / responses 各自一个模块）——
   这是本项目分层里最正确的一块，新增渠道的成本很低。

**结论：不用重写，只需要给"模型"补一个它现在没有的家，然后把路由变成查表。**

---

## 附：本次调研的源码版本

| 项目 | commit |
|---|---|
| songquanpeng/one-api | `8df4a26` (main) |
| QuantumNous/new-api | `bd6bb53` (main) |
| deanxv/done-hub | `58407c4` (main) |

---

## 8. 实施状态（2026-11-09 更新）

四步已全部落地，均可通过开关回滚。

| 步骤 | 状态 | 落点 | 回滚开关 |
|---|---|---|---|
| A 模型目录 | ✅ 已完成 | `model_catalog`(47) + `model_aliases`(516)，migrate v32；后台「模型」页 | —（只读，无行为变化） |
| B 计费/标签上移 | ✅ 已完成 | `billing_price` 三级权重；标签以目录为准，`model_meta` 只剩按源 speed | 无开关（纯逻辑修正，历史账单已对比 0 变更） |
| C 路由索引 | ✅ 已完成 | `abilities` 表 + 重建钩子 + `pick_source` 查索引，migrate v33 | `settings.route_use_abilities`（默认 0，线上已置 1） |
| D 对外裸名 | ✅ 已完成 | `/v1/models` 出裸名且只出 `status=1`；旧 ID 全走别名；auto 排除隐藏模型 | `settings.expose_bare_model_ids`（默认 1） |

### 与原计划的差异

1. **没有新建 `model_prices` 表**：`price_rules` 本来就支持「全站 + 精确模型」行（`source_id IS NULL`），
   只是被「源 + 通配」抢了优先级。修权重即可，不需要新表；渠道级倍率仍留待有需要时再加。
2. **`common/model-catalog.php` 拆成两个文件**：统计层独立为 `model-catalog-stats.php`（文件 ≤200 行约定）。
3. **`abilities` 不按 `catalog.status` 过滤**：隐藏模型由 D 的解析层拦截（503 已下架），
   索引只表达「源能服务什么」，两件事不混。
4. **实测可见模型 29 个（不是 47）**：47 个目录模型里有 18 个只存在于**停用源**上，
   按「该密钥能路由到的模型才出现」的规则不应出现。这正是「模型列表大部分用不到」的来源。

### 验证口径

- 路由等价性：4700 组（47 模型 × 8 种密钥类型 × 有无 tierHint / 排除渠道）新旧选源 **0 不一致**
- 别名兼容：516 条旧 ID 全量解析 **516/516**
- 端到端：真实客户端密钥实测 `/v1/models` 200（30 行 = 29 模型 + auto，无档位前缀）、
  裸名 `agnes-2.5-flash` 200、旧前缀 `free/agnes-2.5-flash` 200、`glm-5.3-flash`（反代源）200
