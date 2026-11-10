<?php
/**
 * 反代渠道列表路由（admin/relay.html「已配置的反代渠道」表）
 *
 * 职责：把 api_sources 里「协议已登记为反代」的全局源（user_id IS NULL）投影成
 * 前端可读行：协议展示名、账号标签（从启用密钥解密后提取，绝不回显凭据）、
 * 全部密钥明细（id/备注/账号标签/启停/积分/签到计划）、模型行（vision + 倍率）、
 * 密钥数、模型数。
 *
 * 积分与签到状态读 relay_account_state 的缓存（由 relay-cron 定时刷新），
 * 列表页不直接打上游，打开即显示上一次结果；需要最新值用「刷新积分」按钮。
 *
 * 只读；新增/编辑/启停/删除仍走 source_save / source_toggle / source_delete。
 *
 * 关联：common/relay.php（反代判定单一来源）、common/relay-account.php（账号标签）、
 *       common/relay-state.php（签到/积分缓存）、common/relay-account-ops.php（账号标识）、
 *       api/admin-routes/source-list.php（密钥解密方式一致）、static/js/admin-relay*.js。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/relay.php';
require_once __DIR__ . '/../../common/relay-account.php';
require_once __DIR__ . '/../../common/relay-state.php';
require_once __DIR__ . '/../../common/relay-account-ops.php';
require_once __DIR__ . '/../../common/model-meta.php';

// 积分投影统一走 common/relay-state.php 的 relay_state_credits()，
// 与「API 源 → 编辑」弹窗里每个账号旁边的积分共用同一份字段口径。

/** 状态行取子集：签到计划与最近一次结果 */
function relay_source_checkin(array $st): array
{
    return [
        'enabled'  => (int)$st['checkin_enabled'] === 1,
        'start'    => (string)$st['checkin_start'],
        'end'      => (string)$st['checkin_end'],
        'next_at'  => $st['next_checkin_at'],
        'last_at'  => $st['last_checkin_at'],
        'last_date' => $st['last_checkin_date'],
        'state'    => (string)$st['last_checkin_state'],
        'message'  => (string)$st['last_checkin_msg'],
    ];
}

/**
 * 组装反代源行（保持 priority ASC, id ASC 顺序）。
 *
 * @return list<array<string,mixed>>
 */
function relay_source_items(): array
{
    $protocols = relay_protocols();
    $states = relay_state_all();
    $rows = db()->query('SELECT * FROM api_sources WHERE user_id IS NULL ORDER BY priority ASC, id ASC')->fetchAll();
    $items = [];
    foreach ($rows as $s) {
        if (!relay_is_relay_source($s)) {
            continue;
        }
        $protocol = (string)$s['protocol'];
        $supported = relay_account_supported($protocol);
        $stmt = db()->prepare('SELECT id, note, key_value, enabled FROM source_keys WHERE source_id = ? ORDER BY id ASC');
        $stmt->execute([(int)$s['id']]);
        $keys = $stmt->fetchAll();

        $account = '—';
        $enabledKeys = 0;
        $keyRows = [];
        $firstCredits = null;
        $firstCheckin = null;
        foreach ($keys as $k) {
            $plain = key_decrypt((string)$k['key_value']);
            $label = relay_account_label($protocol, $plain);
            $accountKey = relay_account_key($protocol, $plain);
            $st = $states[(int)$s['id']][$accountKey] ?? relay_state_defaults();
            $credits = relay_state_credits($st);
            $checkin = relay_source_checkin($st);
            $keyRows[] = [
                'id'          => (int)$k['id'],
                'note'        => (string)$k['note'],
                'account'     => $label,
                'account_key' => $accountKey,
                'enabled'     => (int)$k['enabled'] === 1,
                'credits'     => $credits,
                'checkin'     => $checkin,
            ];
            if ((int)$k['enabled'] !== 1) {
                continue;
            }
            $enabledKeys++;
            if ($account === '—') {
                $account = $label;
            }
            // 主账号（第一个启用密钥）的积分/签到用于表格主行展示
            if ($firstCredits === null) {
                $firstCredits = $credits;
                $firstCheckin = $checkin;
            }
        }

        // 按「账号」聚合（同一账号可能配了主/备多把凭据）：列表页要的是
        // 「每个账号旁边各自的积分与签到」，不是每个 key 一行。
        $accounts = [];
        foreach ($keyRows as $kr) {
            $ak = (string)($kr['account_key'] ?? '');
            if ($ak === '') {
                continue;
            }
            if (!isset($accounts[$ak])) {
                $accounts[$ak] = [
                    'account_key' => $ak,
                    'account'     => (string)$kr['account'],
                    'credits'     => $kr['credits'],
                    'checkin'     => $kr['checkin'],
                    'enabled'     => false,
                    'keys'        => [],
                ];
            }
            $accounts[$ak]['keys'][] = ['id' => (int)$kr['id'], 'note' => (string)$kr['note'], 'enabled' => (bool)$kr['enabled']];
            if (!empty($kr['enabled'])) {
                $accounts[$ak]['enabled'] = true;
            }
            if ($accounts[$ak]['account'] === '—' && (string)$kr['account'] !== '') {
                $accounts[$ak]['account'] = (string)$kr['account'];
            }
        }
        $accounts = array_values($accounts);
        // 合计剩余与「积分已用完」账号数：主行一眼看出这条渠道还能不能用
        $remainSum = 0.0;
        $exhausted = 0;
        $unknown = 0;
        foreach ($accounts as $a) {
            if (!$a['enabled']) {
                continue;
            }
            $rm = $a['credits']['remain'] ?? null;
            if ($rm === null) {
                $unknown++;
                continue;
            }
            $remainSum += (float)$rm;
            if ((float)$rm <= 0) {
                $exhausted++;
            }
        }

        $models = json_decode((string)$s['models'], true);
        $models = is_array($models)
            ? array_values(array_filter($models, static fn($m): bool => is_string($m) && $m !== ''))
            : [];

        // 模型行：models 里每个模型 + model_meta 的 vision/multiplier（倍率 NULL=上游未提供）
        $meta = model_meta_for_source((int)$s['id']);
        $modelRows = [];
        foreach ($models as $m) {
            $modelRows[] = [
                'id'         => $m,
                'vision'     => (int)($meta[$m]['vision'] ?? 0) === 1,
                'multiplier' => $meta[$m]['multiplier'] ?? null,
            ];
        }

        $items[] = [
            'id'            => (int)$s['id'],
            'name'          => (string)$s['name'],
            'protocol'      => $protocol,
            'protocol_name' => (string)($protocols[$protocol]['name'] ?? $protocol),
            'account'       => $account,
            'keys'          => $keyRows,
            // 账号维度（列表页每个账号一行，各自带积分/签到）
            'accounts'      => $accounts,
            'credits_sum'   => round($remainSum, 2),
            'accounts_exhausted' => $exhausted,
            'accounts_unknown'   => $unknown,
            'base_url'      => (string)$s['base_url'],
            'enabled'       => (int)$s['status'] === 1,
            'key_count'     => $enabledKeys,
            'models'        => $models,
            'model_rows'    => $modelRows,
            'model_count'   => count($models),
            'priority'      => (int)$s['priority'],
            'account_supported' => $supported,
            'credits'       => $firstCredits ?? relay_state_credits(relay_state_defaults()),
            'checkin'       => $firstCheckin ?? relay_source_checkin(relay_state_defaults()),
        ];
    }
    return $items;
}

if ($route === 'relay_sources') {
    $items = relay_source_items();
    api_ok(['items' => $items, 'total' => count($items)]);
}

api_err('未知接口', 404);
