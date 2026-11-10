<?php
/**
 * 反代账号统一操作层（积分查询 / 每日签到 / 账号标识）
 *
 * 后台的「积分默认显示 + 自动签到」要对所有已支持渠道生效，但每家上游的
 * 凭据结构、接口路径、返回字段都不一样。本文件把差异收敛成三个函数：
 *   - relay_account_key()      凭据 → 稳定账号标识（跨保存不变）
 *   - relay_account_credits()  凭据 → 剩余/总额/已用/比例（失败给可读原因）
 *   - relay_account_checkin()  凭据 → claimed/already/unsupported/failed + 文案
 *
 * 目前支持 WorkBuddy 与 Trae；其余协议明确返回 unsupported，不假装成功。
 *
 * 关联：common/trae-account.php、common/workbuddy-billing.php（上游实现）、
 *       common/relay-cron.php、api/admin-routes/relay-account.php（调用方）。
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-auth.php';
require_once __DIR__ . '/trae-account.php';
require_once __DIR__ . '/workbuddy-billing.php';

/** 该协议是否支持积分/签到（其余反代渠道只做转发） */
function relay_account_supported(string $protocol): bool
{
    return in_array($protocol, ['trae', 'workbuddy'], true);
}

/** 从明文凭据推出稳定账号标识；识别失败返回空串 */
function relay_account_key(string $protocol, string $plain): string
{
    $plain = trim($plain);
    if ($plain === '') {
        return '';
    }
    $uid = '';
    if ($protocol === 'trae') {
        $cred = trae_parse_credential_json($plain);
        $uid = $cred !== null ? trim((string)($cred['userId'] ?? '')) : '';
    } elseif ($protocol === 'workbuddy') {
        $cred = workbuddy_parse_credential($plain);
        $uid = $cred !== null ? trim((string)($cred['uid'] ?? '')) : '';
    }
    if ($uid !== '') {
        return mb_substr($uid, 0, 64);
    }
    // 凭据里没有账号 ID（如裸 API Key）时退化为内容指纹：同一把钥匙仍是同一账号
    return 'k:' . substr(hash('sha256', $protocol . "\0" . $plain), 0, 24);
}

/**
 * 某反代源下所有启用密钥的账号视图。
 * @return list<array{key_id:int,account_key:string,plain:string}>
 */
function relay_account_keys(int $sourceId, string $protocol): array
{
    if ($sourceId <= 0) {
        return [];
    }
    $stmt = db()->prepare('SELECT id, key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC');
    $stmt->execute([$sourceId]);
    $out = [];
    foreach ($stmt->fetchAll() as $row) {
        $plain = key_decrypt((string)$row['key_value']);
        $account = relay_account_key($protocol, $plain);
        if ($account === '') {
            continue;
        }
        $out[] = ['key_id' => (int)$row['id'], 'account_key' => $account, 'plain' => $plain];
    }
    return $out;
}

/**
 * 查询积分（不落库，由调用方决定缓存）。
 * @return array{ok:bool,remain:?float,total:?float,consumed:?float,ratio:?float,error:string,message:string}
 */
function relay_account_credits(string $protocol, string $plain): array
{
    $fail = static fn(string $msg): array => ['ok' => false, 'remain' => null, 'total' => null,
        'consumed' => null, 'ratio' => null, 'error' => $msg, 'message' => $msg];
    try {
        if ($protocol === 'trae') {
            $cred = trae_parse_credential_json($plain);
            if ($cred === null) {
                return $fail('Trae 凭据格式不对，请重新上传 storage.json');
            }
            $err = trae_credential_error($cred);
            if ($err !== '') {
                return $fail($err);
            }
            $r = trae_fetch_credits($cred);
            return [
                'ok' => true, 'remain' => $r['remain'] ?? null, 'total' => $r['total'] ?? null,
                'consumed' => $r['consumed'] ?? null, 'ratio' => $r['ratio'] ?? null,
                'error' => '', 'message' => (string)($r['message'] ?? ''),
            ];
        }
        if ($protocol === 'workbuddy') {
            $cred = workbuddy_parse_credential($plain);
            if ($cred === null) {
                return $fail('WorkBuddy 凭据格式不对');
            }
            $r = workbuddy_fetch_credits($cred);
            if (!$r['ok']) {
                return $fail((string)($r['error'] ?? '上游拒绝'));
            }
            // WorkBuddy 只给「各套餐剩余额度合计」，没有总额/已用，缺的字段保持 NULL
            return ['ok' => true, 'remain' => $r['total'], 'total' => null, 'consumed' => null,
                'ratio' => null, 'error' => '', 'message' => '剩余 ' . (string)$r['total']];
        }
    } catch (Throwable $e) {
        return $fail($e->getMessage());
    }
    return $fail('该渠道暂不支持积分查询');
}

/**
 * 执行一次每日签到。
 * @return array{state:string,message:string} state=claimed|already|unsupported|failed|disabled
 */
function relay_account_checkin(string $protocol, string $plain): array
{
    try {
        if ($protocol === 'trae') {
            $cred = trae_parse_credential_json($plain);
            if ($cred === null) {
                return ['state' => 'failed', 'message' => 'Trae 凭据格式不对'];
            }
            $err = trae_credential_error($cred);
            if ($err !== '') {
                return ['state' => 'failed', 'message' => $err];
            }
            $r = trae_claim_checkin($cred);
            $map = ['claimed' => 'claimed', 'already-claimed' => 'already',
                'disabled' => 'unsupported', 'failed' => 'failed'];
            return ['state' => $map[(string)($r['state'] ?? 'failed')] ?? 'failed',
                'message' => (string)($r['message'] ?? '')];
        }
        if ($protocol === 'workbuddy') {
            $cred = workbuddy_parse_credential($plain);
            if ($cred === null) {
                return ['state' => 'failed', 'message' => 'WorkBuddy 凭据格式不对'];
            }
            $r = workbuddy_claim_checkin($cred);
            return ['state' => (string)($r['state'] ?? 'failed'), 'message' => (string)($r['message'] ?? '')];
        }
    } catch (Throwable $e) {
        return ['state' => 'failed', 'message' => $e->getMessage()];
    }
    return ['state' => 'unsupported', 'message' => '该渠道暂不支持签到'];
}
