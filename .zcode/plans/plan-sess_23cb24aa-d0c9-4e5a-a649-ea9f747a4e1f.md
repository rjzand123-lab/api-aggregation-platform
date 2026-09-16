## 目标
为 API 网关加"DeepSeek 优化"补丁：**以密钥（client_keys）为单位**，由用户/管理员决定该密钥是否启用 DS 优化。启用后，网关对**该密钥发往 DeepSeek 系模型**（模型名以 deepseek 开头，如 deepseek-v4-flash）的请求，自动注入特调参数 `thinking={"type":"enabled"}` 与 `temperature=0.1`（复刻此前抓到的 Trae 对 DeepSeek 的特调），提升编码场景稳定性。

**策略**（用户未作答，采用推荐项）：
- 注入参数：thinking.enabled + temperature 0.1
- 新密钥默认关闭（ds_opt=0），用户显式开启才生效
- 客户端显式传了 temperature/thinking 时不覆盖（缺省才补）

## 改动清单

### 1. 数据库迁移（common/migrate.php + install/schema.sql）
- `DB_MIGRATION_VERSION` 由 `'13'` 改为 `'14'`（migrate.php:27）
- 在迁移函数末尾追加幂等分支：`if (!db_has_column('client_keys','ds_opt')) { ALTER TABLE client_keys ADD COLUMN ds_opt TINYINT NOT NULL DEFAULT 0 COMMENT 'DeepSeek优化开关:0=关 1=开' AFTER key_type; }`
- `install/schema.sql` 的 client_keys 建表语句同步加 `ds_opt TINYINT NOT NULL DEFAULT 0` 列（新装库）

### 2. 后台 API（api/admin.php）
- `keys` 列表 SELECT（:330）加 `k.ds_opt`
- `key_create`（:335）接收可选 `ds_opt`（默认 0），INSERT 带该列
- 在 `key_toggle/key_delete/key_type_update` 分组（:358-374）追加 `key_ds_toggle` 路由：`UPDATE client_keys SET ds_opt = 1 - ds_opt WHERE id = ?` + `cache_clear('keys')`

### 3. 前台 API（api/user.php）
- `keys` 列表 SELECT（:147）加 `ds_opt`，并在遍历中转 int（:150-156 处）
- `key_create`（:163）接收可选 `ds_opt`（默认 0），INSERT 带该列
- 新增 `key_ds_toggle` 路由：`UPDATE client_keys SET ds_opt = 1 - ds_opt WHERE id = ? AND user_id = ?`（仅本人，仿 key_toggle :206 的写法）+ `cache_clear('keys')`

### 4. 后台密钥界面（static/js/admin-keys.js）
- 表格（:27）加"DS优化"列；行渲染（:32-46）加 `ds_opt` 徽章（开/关）
- 行内操作（:41-45）加"DS优化"切换按钮（data-act="ds"），事件分发（:47-53）支持
- 新建弹窗（:57-115）加"DeepSeek 优化"开关（默认关），提交 body 带 `ds_opt`

### 5. 前台密钥界面（static/js/user-keys.js）
- 表格（:36）加"DS优化"列；行渲染（:42-56）加 `ds_opt` 徽章
- 行内操作（:49-54）加"DS优化"切换按钮（data-act="ds"），事件分发（:57-70）支持（调 `route=key_ds_toggle`）
- 新建弹窗（:75-127）加"DeepSeek 优化"开关（默认关），提交 body 带 `ds_opt`

### 6. 网关注入（v1/index.php）
- 在 reasoning_effort 归一化块（:223-239）之后、多模态守卫（:241）之前插入：
```php
// ---------- DeepSeek 优化：密钥级开关，对 deepseek 系模型注入特调参数 ----------
$dsOpt = (int)($client['ds_opt'] ?? 0);
if ($dsOpt === 1 && str_starts_with(strtolower($model), 'deepseek')) {
    if (!isset($upstreamBody['thinking']))    { $upstreamBody['thinking']    = ['type' => 'enabled']; }
    if (!isset($upstreamBody['temperature'])) { $upstreamBody['temperature'] = 0.1; }
}
```
- `$client` 来自 `auth_bearer()`（SELECT *，自动带出新列）；`$model` 是 split_model_prefix 后的裸模型名（已去档位前缀）；`$upstreamBody` 在此处可安全修改，且 `proxy_with_failover` 只读该数组、故障切换仅改 model，注入参数全程透传
- 改开关后依赖现有 `cache_clear('keys')` 清 `auth:*` 缓存（APCu 10s/Redis 15s），切换后需重发一次请求才会刷新，符合现有密钥管理的缓存约定

## 验证
1. 运行迁移：访问任意 v1 接口触发 `migrate_db()`，确认 `SHOW COLUMNS FROM client_keys` 出现 `ds_opt`（或直接 php 执行迁移）
2. 后台 keys 列表出现"DS优化"列，可切换；前台 keys 列表同理（仅本人可见/可切）
3. 用一把开了 ds_opt 的密钥 curl 调 `/v1/chat/completions`（模型 deepseek-v4-flash），再查 `request_logs.request_body`，确认 JSON 顶层出现 `"thinking":{"type":"enabled"}` 与 `"temperature":0.1`
4. 关闭后同一请求不注入；客户端显式传 temperature 时不覆盖
5. 结束后运行项目规则检查脚本（scripts/check_rules.php --staged，若存在），修复违规

## 附带说明
- 不涉及 nginx/PHP 配置层改动（遵循记忆里"代码内处理、不动配置层"的偏好）
- 判断"DS 系模型"用模型名前缀（deepseek*），而非写死源 id=9，便于未来新增其他 DeepSeek 源
- 完成后更新知识库（kb_check_changes + 受影响知识页）
