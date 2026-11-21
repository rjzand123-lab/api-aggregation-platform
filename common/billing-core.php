<?php
/**
 * 计费核心：余额变动、请求扣费、余额入账
 * 被 common/billing.php require。
 * 数据表：balance_logs 流水 · users.balance/granted_balance 钱包 · client_keys.quota_* 密钥封顶
 */
declare(strict_types=1);

function _billing_check_expiry(int $userId, array $row): float
{
    $granted = (float)$row['granted_balance'];
    $expireAt = $row['granted_expire_at'];
    if ($expireAt !== null && strtotime($expireAt) < time()) {
        $granted = 0.0;
        db()->prepare('UPDATE users SET granted_balance = 0 WHERE id = ?')->execute([$userId]);
    }
    return $granted;
}

function _billing_calc_grant_delta(float $delta, float $granted, array $meta, int $userId, array $row): float
{
    if ($delta < 0) {
        return -min($granted, -$delta);
    }
    
    $grantDelta = round(min(max((float)($meta['grant_part'] ?? 0), 0), $delta), 6);
    
    if ($grantDelta > 0 && isset($meta['expire_days'])) {
        $expireDays = (int)$meta['expire_days'];
        if ($expireDays > 0) {
            $newExpireAt = date('Y-m-d H:i:s', strtotime("+$expireDays days"));
            $currentExpire = $row['granted_expire_at'];
            if ($currentExpire === null || strtotime($newExpireAt) < strtotime($currentExpire)) {
                db()->prepare('UPDATE users SET granted_expire_at = ? WHERE id = ?')
                    ->execute([$newExpireAt, $userId]);
            }
        }
    }
    
    return $grantDelta;
}

function _billing_insert_log(int $userId, float $delta, float $grantDelta, string $type, string $remark, string $operator, array $meta, array $row): void
{
    $tokens = is_array($meta['tokens'] ?? null) ? $meta['tokens'] : [];
    db()->prepare(
        'INSERT INTO balance_logs
            (user_id, client_key_id, type, amount, balance_after, grant_part, model, source_id,
             prompt_tokens, completion_tokens, cached_tokens, request_log_id, remark, operator)
         VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)'
    )->execute([
        $userId,
        (($meta['key_id'] ?? 0) > 0) ? (int)$meta['key_id'] : null,
        $type,
        $delta,
        round(max(0.0, (float)$row['balance'] + $delta), 6), // 与 UPDATE 的 GREATEST(0,...) 一致：余额不足时扣到 0，不出现负余额流水
        abs($grantDelta),
        mb_substr((string)($meta['model'] ?? ''), 0, 100, 'UTF-8'),
        (($meta['source_id'] ?? 0) > 0) ? (int)$meta['source_id'] : null,
        max(0, (int)($tokens['prompt'] ?? 0)),
        max(0, (int)($tokens['completion'] ?? 0)),
        max(0, (int)($tokens['cached'] ?? 0)),
        (($meta['request_log_id'] ?? 0) > 0) ? (int)$meta['request_log_id'] : null,
        mb_substr($remark, 0, 200, 'UTF-8'),
        mb_substr($operator, 0, 50, 'UTF-8'),
    ]);
}

/**
 * 余额变动核心（入账与扣减同一入口）。
 * $delta 正=入账、负=扣减；扣减按「先扣赠送、不足再扣充值」自动拆分赠送部分。
 */
function billing_apply(int $userId, float $delta, string $type, string $remark, string $operator, array $meta = []): void
{
    $stmt = db()->prepare('SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?');
    $stmt->execute([$userId]);
    $row = $stmt->fetch();
    if (!$row) {
        return;
    }
    
    $delta = round($delta, 6);
    $granted = _billing_check_expiry($userId, $row);
    $grantDelta = _billing_calc_grant_delta($delta, $granted, $meta, $userId, $row);
    
    // 余额/赠送均 clamp ≥0：防止「充值少量后发起超大请求」把余额扣成负数（透支白嫖），
    // 流水 balance_after 同步 clamp 保持一致（见 _billing_insert_log）。
    db()->prepare('UPDATE users SET granted_balance = GREATEST(0, granted_balance + ?), balance = GREATEST(0, balance + ?) WHERE id = ?')
       ->execute([$grantDelta, $delta, $userId]);
    
    _billing_insert_log($userId, $delta, $grantDelta, $type, $remark, $operator, $meta, $row);
}

/** 上游成功后的扣费：算价 → 扣余额 → 累加密钥已用额度 → 回写日志消费列。返回本次消费（元） */
function billing_charge(array $client, int $sourceId, string $model, array $tokens, int $requestLogId = 0): float
{
    $userId = billing_user_id($client);
    if ($userId <= 0) {
        return 0.0;
    }
    $cost = billing_cost(billing_price($sourceId, $model), $tokens);
    if ($cost <= 0) {
        return 0.0;
    }
    $keyId = (int)($client['id'] ?? 0);
    billing_apply($userId, -$cost, 'consume', '模型 ' . $model . ' 调用消费', 'system', [
        'key_id' => $keyId,
        'model' => $model,
        'source_id' => $sourceId,
        'tokens' => $tokens,
        'request_log_id' => $requestLogId,
    ]);
    if ($keyId > 0) {
        db()->prepare('UPDATE client_keys SET quota_used = quota_used + ? WHERE id = ?')->execute([$cost, $keyId]);
        // 立即失效该密钥的 auth 缓存行：gate 的封顶检查读的是缓存里的 quota_used，
        // 不失效的话封顶最多滞后一个 TTL（15s），会被并发请求打穿；失效后下次请求重新查库。
        $kv = (string)($client['key_value'] ?? '');
        if ($kv !== '') {
            if (apcu_avail()) {
                try { apcu_delete('auth:' . $kv); } catch (Throwable $e) {}
            }
            $r = redis();
            if ($r) {
                try { $r->del('auth:' . $kv); } catch (Throwable $e) {}
            }
        }
    }
    if ($requestLogId > 0) {
        db()->prepare('UPDATE request_logs SET cost = ? WHERE id = ?')->execute([$cost, $requestLogId]);
    }
    return $cost;
}

/**
 * 余额入账（充值/赠送/卡密兑换/后台调整）。
 * @param float $grantPart 计入「赠送额度」的金额（0..$amount），其余计入充值；扣减请勿用本函数
 * @param array $meta 额外元数据，如 expire_days（赠送有效期天数）
 */
function billing_credit(int $userId, float $amount, float $grantPart, string $type, string $remark, string $operator, array $meta = []): float
{
    $amount = round($amount, 6);
    if ($userId <= 0 || $amount <= 0) {
        return 0.0;
    }
    // 合并 grant_part 到 meta
    $meta['grant_part'] = $grantPart;
    billing_apply($userId, $amount, $type, $remark, $operator, $meta);
    return $amount;
}
