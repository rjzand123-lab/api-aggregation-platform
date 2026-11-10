<?php
/** 管理员 API 源列表路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/relay.php';

if ($route === 'sources') {
    require_once __DIR__ . '/../../common/model-meta.php';
    $sources = db()->query('SELECT * FROM api_sources WHERE user_id IS NULL ORDER BY priority ASC, id ASC')->fetchAll();
    // 反代账号状态（积分缓存）只查一次，按 [source_id][account_key] 取
    $relayStates = null;
    foreach ($sources as &$s) {
        $stmt = db()->prepare('SELECT id, note, key_value, enabled, request_count, success_count, fail_count FROM source_keys WHERE source_id = ? ORDER BY id ASC');
        $stmt->execute([(int)$s['id']]);
        $keys = $stmt->fetchAll();
        foreach ($keys as &$k) {
            $k['key_value'] = key_decrypt((string)$k['key_value']);
            $k['enabled'] = (int)$k['enabled'] === 1;
        }
        unset($k);
        // 反代源：给每条凭据补一个可读的账号标签（Trae 账号名/UID、WorkBuddy uid/域名），
        // 弹窗「账号凭据」区域据此显示账号身份，避免只看到一大串 JSON 分不清是哪个号。
        // 标签规则与反代渠道列表页共用 relay_account_label（截断标识，不含 token）。
        if (relay_is_relay_source($s)) {
            require_once __DIR__ . '/../../common/relay-account.php';
            require_once __DIR__ . '/../../common/relay-account-ops.php';
            require_once __DIR__ . '/../../common/relay-state.php';
            if ($relayStates === null) {
                $relayStates = relay_state_all();
            }
            $protocol = (string)$s['protocol'];
            foreach ($keys as &$k2) {
                $plain = (string)$k2['key_value'];
                $accountKey = relay_account_key($protocol, $plain);
                $k2['account'] = relay_account_label($protocol, $plain);
                // account_key 供前端把「一键签到」的结果对回具体行；
                // credits 是 cron / 手动刷新的缓存（不含 token，纯数字）
                $k2['account_key'] = $accountKey;
                $k2['credits'] = relay_state_credits($relayStates[(int)$s['id']][$accountKey] ?? relay_state_defaults());
            }
            unset($k2);
        }
        $s['keys'] = $keys;
        // 模型标签：model_meta（前端弹窗展示勾选/测速结果）
        $s['model_meta'] = model_meta_for_source((int)$s['id']);
        // 反代判定由后端单一来源给出（relay_protocols），前端不再镜像协议表
        $s['is_relay'] = relay_is_relay_source($s);
        $s['relay_name'] = $s['is_relay']
            ? (string)(relay_protocols()[(string)$s['protocol']]['name'] ?? $s['protocol']) : '';
    }
    unset($s);
    api_ok(['sources' => $sources]);
}
