---
kind: card
name: API源管理
category: 功能
scope: project
source_files:
  - common/router.php
  - common/crypt.php
  - common/redis.php
  - common/probe.php
  - api/admin-routes/source-list.php
  - api/admin-routes/source-manage.php
  - api/admin-routes/source-test.php
  - api/user-routes/source-list.php
  - api/user-routes/source-manage.php
  - api/user-routes/source-test.php
---

# API源管理

## 模块定位

API源（`api_sources`）是把一个上游（智谱/DeepSeek/NVIDIA/小米MiMo…）抽象为「一个接入单元」的数据实体，下挂多个上游密钥（`source_keys`）。后台维护**全局源**（`user_id IS NULL`），个人中心维护**用户自接源**（`user_id = 本人`）；两类源共用同一套保存/启停/删除/复制路由，但权限与档位语义不同。

## 关键设计/机制

### 数据模型

- `api_sources`：`id / user_id（NULL=全局源）/ name / base_url / protocol（openai|anthropic）/ balance_url / tier（0免费1中等2高级3付费）/ models（JSON 数组，支持 "*" 全放行）/ vision_models / model_map / extra_headers（JSON 对象）/ use_proxy / priority（升序生效）/ status`，另有老库 `api_key` 字段仅作能力探测回退。
- `source_keys`：`source_id / note / key_value / enabled / request_count / success_count / fail_count / consecutive_fail / last_used`，后三列支撑多密钥顺序主备与冷却恢复。

### 上游密钥密文存储

`key_encrypt()`（`common/crypt.php`）用 **AES-256-GCM** 加密，密钥文件 `.keys/enc.key`（nginx 已屏蔽、权限 600），`hash('sha256', $raw, true)` 派生 32 字节密钥；密文格式 `base64(iv[12] + tag[16] + ciphertext)`，带 `v2:` 前缀标识。`key_decrypt()` 对非 `v2:` 前缀或解密失败**原样返回**（兼容老明文数据）。列表接口（`source-list.php`）会解密 `key_value` 供后台展示。

### 管理端 CRUD（api/admin-routes/source-manage.php）

- `source_save`：校验 `base_url / balance_url` 必须通过 `FILTER_VALIDATE_URL`；`models` 经 `models_to_json()` 归一（兼容 JSON 数组 / 逗号分隔文本 / PHP 数组三种输入，去重去空）；`model_map / extra_headers` 经 `json_parse_textarea()` 校验；`tier` clamp 0..3、`priority` ≥ 0、`use_proxy` 0/1。keys 采用**全量重建**：`DELETE FROM source_keys WHERE source_id=?` 后逐条 `key_encrypt` 插入。
- `source_clone`：复制全部字段，名称追加「 (副本)」，`status` 强制置 0，source_keys 密文**原样搬移**（已加密无需再处理），实现「同平台多 Key」主备接入的快速复制。
- `source_delete`：先删 source_keys 再删 api_sources；`source_toggle`：`status = 1 - status`。
- 列表（`source-list.php`）：只查全局源（`user_id IS NULL`），按 `priority ASC, id ASC` 排序，附带各源密钥与计数。

### 用户自接源（api/user-routes/source-manage.php）

- 全部操作 `WHERE user_id = ?` 限定本人，`rowCount() === 0` 报 404「API源不存在或无权操作」。
- `source_save` **强制 `tier = 2`**（用户不可选档位）；路由时自有源不受密钥档位限制——`common/router.php` 的 `source_route_allowed()` 对「源归属 == 当前用户」直接放行，全局源才走 `key_type_allows_tier` 严格对应。
- 密钥保存用**差量更新**（与后台全量重建不同）：事务内 UPDATE 已提交的 kid、INSERT 新密钥、DELETE 不在提交列表的密钥；至少需要一个有效密钥，否则 400。
- 路由优先：`sources_for_user()` 返回「自有源在前、全局源在后」，各自按 priority 升序，实现用户自接源优先于全局源。

### 多密钥顺序主备与缓存

`common/router.php` 的 `source_keys_enabled()` 取某源全部启用密钥，走 APCu 10s → Redis 30s → DB 三级缓存；`consecutive_fail > 0` 且 `last_used` 距今超 1 分钟（冷却期）的密钥用单个批量 UPDATE 恢复为 0。转发时固定用第一个启用密钥，失败自动切下一个（见 proxy 转发链路）。任何源写操作后 `cache_clear('sources')`：内部拆分 `cache_clear_redis()`（Redis `sources_enabled`、`source_keys:*`、`rate:source:*`）与 `cache_clear_apcu()`（APCu 对应键 + 迭代器删匹配键）。

### 模型列表可见性（api/user-routes/source-list.php）

`models` 路由按密钥类型过滤（`source_route_allowed`），只列当前密钥可调档位的模型；模型 id 加档位前缀 `tier_model_prefix($tier)`（`free/`、`mid/`、`high/`…，如 `free/glm-4.7-flash`），跳过 `"*"` 并去重；客户端也可用带前缀的模型名精确限定档位。

## 与外部的关系

- 探测/测试：`source_test / balance / source_fetch_models` 三个路由（admin 与 user 端对称实现）复用 `common/probe-source.php` 与 `common/probe.php`，取「源记录 + 第一个启用密钥明文」做真实上游探测，不写日志不计数。
- 转发链路：`v1` 网关按 tier 前缀解析模型 → `source_route_allowed` 过滤 → `source_keys_enabled` 取主备密钥 → proxy 层按 protocol 构造请求；`common/migrate.php` 负责 api_sources 老库列与 user_id 归属的升级迁移。
