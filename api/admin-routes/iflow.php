<?php
/**
 * 反代（iFlow）渠道操作路由（管理员）
 *
 *   iflow_probe  用 API Key 打一次 GET https://apis.iflow.cn/v1/models；
 *                端点不存在时退化为固定模型列表并标 source=static。
 *
 * 凭据来源：credential（裸 Key 或 {"apiKey":"..."} JSON）。iFlow 无 OAuth，
 * 所以不需要设备码/PAT 登录态；已保存的源在转发时由 source_keys 解密后直接使用。
 *
 * 安全：POST + 管理员会话 + CSRF；Key 只在内存流转；失败日志只用
 * iflow_mask_key() 的前 4 位 + 长度，绝不打印明文。
 *
 * 关联：common/iflow-auth.php、common/iflow-catalog.php、api/admin.php
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/iflow-auth.php';
require_once __DIR__ . '/../../common/iflow-catalog.php';

if ($route === 'iflow_probe') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $raw = $b['credential'] ?? $b['api_key'] ?? $b['apiKey'] ?? '';
    if (is_array($raw)) {
        $raw = (string)json_encode($raw, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    }
    $raw = trim((string)$raw);
    if ($raw === '') {
        api_err('缺少 iFlow API Key：请先在「密钥」框填写控制台签发的 Key', 400);
    }
    $cred = iflow_parse_credential($raw);
    if ($cred === null) {
        api_err('iFlow API Key 格式不正确：请填写裸 Key，或粘贴 {"apiKey":"..."} JSON', 400);
    }
    $r = iflow_remote_models((string)$cred['apiKey'], !empty($b['use_proxy']));
    if (!$r['ok']) {
        error_log('iflow_probe failed key=' . iflow_mask_key((string)$cred['apiKey']) . ' err=' . $r['error']);
        api_err((string)$r['error'], 400);
    }
    api_ok([
        'ok'     => true,
        'count'  => (int)$r['count'],
        'models' => $r['models'],
        'source' => (string)$r['source'],
    ]);
}
