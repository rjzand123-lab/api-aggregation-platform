<?php
/**
 * 后台 API（需管理员会话）
 * 路由分发器：将请求分发到对应的路由处理文件
 */
declare(strict_types=1);
require_once __DIR__ . '/_init.php';

// 管理员会话独立于用户端会话（见 common/auth.php 常量），必须在任何 session_start 前设置
session_name(ADMIN_SESSION_NAME);

$route = (string)($_GET['route'] ?? '');
$method = $_SERVER['REQUEST_METHOD'] ?? 'GET';

// ---------- 公开路由（无需认证） ----------
if (in_array($route, ['login', 'csrf'], true)) {
    require __DIR__ . '/admin-routes/auth.php';
    exit;
}

// ---------- 以下全部需要管理员会话 ----------
api_require_admin($route === 'logout');

// ---------- 认证相关路由 ----------
if (in_array($route, ['logout', 'me'], true)) {
    require __DIR__ . '/admin-routes/auth.php';
    exit;
}

// ---------- 仪表盘 ----------
if ($route === 'dashboard') {
    require __DIR__ . '/admin-routes/dashboard.php';
    exit;
}

// ---------- API 源管理 ----------
if ($route === 'sources') {
    require __DIR__ . '/admin-routes/source-list.php';
    exit;
}

if (in_array($route, ['source_save', 'source_delete', 'source_toggle', 'source_clone'], true)) {
    require __DIR__ . '/admin-routes/source-manage.php';
    exit;
}

if (in_array($route, ['source_fetch_models', 'source_test', 'balance', 'source_speed_test'], true)) {
    require __DIR__ . '/admin-routes/source-test.php';
    exit;
}

// ---------- 模型管理（模型目录列表 / 保存 / 显隐切换） ----------
if (in_array($route, ['models', 'model_save', 'model_toggle'], true)) {
    require __DIR__ . '/admin-routes/models.php';
    exit;
}

// ---------- 反代（WorkBuddy）渠道操作 ----------
if (in_array($route, ['wb_protocols', 'wb_login_start', 'wb_login_poll', 'wb_fetch_models', 'wb_credits', 'wb_checkin', 'wb_probe_effort'], true)) {
    require __DIR__ . '/admin-routes/workbuddy.php';
    exit;
}

// ---------- 反代（Qoder）渠道操作 ----------
if (in_array($route, ['qoder_pat_login', 'qoder_probe'], true)) {
    require __DIR__ . '/admin-routes/qoder.php';
    exit;
}

// ---------- 反代（Qwen Code）渠道操作：设备码登录 ----------
if (in_array($route, ['qwencode_device_start', 'qwencode_device_poll'], true)) {
    require __DIR__ . '/admin-routes/qwencode.php';
    exit;
}

// ---------- 反代（Kiro）渠道操作：AWS SSO OIDC 设备码登录 ----------
if (in_array($route, ['kiro_device_start', 'kiro_device_poll'], true)) {
    require __DIR__ . '/admin-routes/kiro.php';
    exit;
}

// ---------- 反代（iFlow）渠道操作：API Key 探测模型目录 ----------
if ($route === 'iflow_probe') {
    require __DIR__ . '/admin-routes/iflow.php';
    exit;
}

// ---------- 反代（Gemini CLI / Google Code Assist）渠道操作：凭据验证 + 模型目录 ----------
if (in_array($route, ['geminicli_creds_check', 'geminicli_probe'], true)) {
    require __DIR__ . '/admin-routes/geminicli.php';
    exit;
}

// ---------- 反代（Trae）渠道操作：上传凭据文件解析 + 模型目录 ----------
if (in_array($route, ['trae_cred_parse', 'trae_probe', 'trae_models_import'], true)) {
    require __DIR__ . '/admin-routes/trae.php';
    exit;
}

// ---------- 反代（Trae）计费：积分 / 签到 / 倍率 ----------
if (in_array($route, ['trae_credits', 'trae_checkin', 'trae_rates'], true)) {
    require __DIR__ . '/admin-routes/trae-billing.php';
    exit;
}

// ---------- 反代渠道列表（具体源 + 账号标签，admin/relay.html） ----------
if ($route === 'relay_sources') {
    require __DIR__ . '/admin-routes/relay-sources.php';
    exit;
}

// ---------- 反代账号状态：签到计划（每天窗口内随机时间）+ 积分立即刷新 + 一键签到全部账号 ----------
if (in_array($route, ['relay_checkin_save', 'relay_credits_refresh', 'relay_checkin_all'], true)) {
    require __DIR__ . '/admin-routes/relay-account.php';
    exit;
}

// ---------- 反代渠道自检：实现文件 / 渠道统计 / 可达性探测 ----------
if (in_array($route, ['relay_status', 'relay_probe'], true)) {
    require __DIR__ . '/admin-routes/relay-status.php';
    exit;
}

// ---------- 密钥管理 ----------
if (in_array($route, ['keys', 'key_create', 'key_toggle', 'key_delete', 'key_type_update', 'key_ds_toggle', 'key_rep_toggle', 'key_prefer_toggle', 'key_batch'], true)) {
    require __DIR__ . '/admin-routes/keys.php';
    exit;
}

// ---------- 用户管理 ----------
if (in_array($route, ['users', 'user_sources', 'user_create', 'user_set_level', 'user_toggle', 'user_reset_pass'], true)) {
    require __DIR__ . '/admin-routes/users.php';
    exit;
}

// ---------- 日志管理 ----------
if (in_array($route, ['logs_purge', 'logs', 'log_payload'], true)) {
    require __DIR__ . '/admin-routes/logs.php';
    exit;
}

// ---------- 财务：余额、流水、密钥消费封顶 ----------
if (in_array($route, ['balance_adjust', 'balance_logs', 'key_quotas', 'key_quota_set'], true)) {
    require __DIR__ . '/admin-routes/billing.php';
    exit;
}

// ---------- 计费费率与余额拦截开关 ----------
if (in_array($route, ['price_list', 'price_save', 'price_delete', 'billing_switch'], true)) {
    require __DIR__ . '/admin-routes/prices.php';
    exit;
}

// ---------- 充值卡密 ----------
if (in_array($route, ['redeem_create', 'redeem_list', 'redeem_void'], true)) {
    require __DIR__ . '/admin-routes/redeem.php';
    exit;
}

// ---------- 系统设置（注册开关/会话超时/营销激励/模型命名模式/路由开关/调试/CDN 真实 IP） ----------
// 注意：settings.php 里实现了哪些 $route，这里就必须列全，否则请求会落到文件末尾的「未知接口」。
if (in_array($route, ['register_status', 'register_set', 'session_settings', 'session_set', 'marketing_settings', 'marketing_set', 'naming_settings', 'naming_set', 'routing_settings', 'routing_set', 'debug_status', 'debug_set', 'debug_clear_log', 'payload_settings', 'payload_set', 'cdn_settings', 'cdn_set'], true)) {
    require __DIR__ . '/admin-routes/settings.php';
    exit;
}

// ---------- 质量保障开关（模块 A–E，见 docs/MODEL_QUALITY_GUARD_DESIGN.md 13 章） ----------
// 单独一个文件：settings.php 已接近 200 行上限，质量开关与既有分组无耦合。
if (in_array($route, ['quality_settings', 'quality_set'], true)) {
    require_once __DIR__ . '/../common/quality-config.php';
    require __DIR__ . '/admin-routes/settings-quality.php';
    exit;
}

// ---------- 代理和 mihomo 管理 ----------
if (in_array($route, ['proxy_get', 'proxy_save', 'mihomo_control', 'proxy_nodes', 'proxy_node_select'], true)) {
    require __DIR__ . '/admin-routes/proxy.php';
    exit;
}

// ---------- 未知路由 ----------
api_err('未知接口: ' . $route, 404);
