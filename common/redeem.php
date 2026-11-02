<?php
/**
 * 充值卡密：码生成、码归一化、兑换落账
 * 兑换用「条件更新 + 事务」防双花：只有把 status 从 0 改成 1 的那一次请求能入账。
 */
declare(strict_types=1);

require_once __DIR__ . '/billing.php';
require_once __DIR__ . '/balance-api.php';

/** 生成一枚卡密：RDM-XXXX-XXXX-XXXX，字符集去掉易混的 0/O/1/I */
function redeem_new_code(): string
{
    $alphabet = '23456789ABCDEFGHJKLMNPQRSTUVWXYZ';
    $max = strlen($alphabet) - 1;
    $groups = [];
    for ($g = 0; $g < 3; $g++) {
        $s = '';
        for ($i = 0; $i < 4; $i++) {
            $s .= $alphabet[random_int(0, $max)];
        }
        $groups[] = $s;
    }
    return 'RDM-' . implode('-', $groups);
}

/** 归一化用户提交的卡密（容忍小写、空格、漏横线），非法输入返回空串 */
function redeem_normalize(string $code): string
{
    $up = strtoupper(preg_replace('/[^A-Za-z0-9]/', '', $code) ?? '');
    if ($up === '') {
        return '';
    }
    $body = substr($up, 0, 3) === 'RDM' ? substr($up, 3) : $up;
    return 'RDM-' . implode('-', str_split($body, 4));
}

/**
 * 尝试兑换一张卡密。
 * @return array ok=true 时含 amount；ok=false 时 reason ∈ not_found/used/void/bad_code
 */
function redeem_try(string $code, int $userId, string $ip): array
{
    $want = redeem_normalize($code);
    if ($want === '' || strlen($want) > 32) {
        return ['ok' => false, 'reason' => 'bad_code'];
    }
    $db = db();
    $db->beginTransaction();
    try {
        $stmt = $db->prepare('UPDATE redeem_codes SET status = 1, used_by = ?, used_at = NOW(), used_ip = ? WHERE code = ? AND status = 0');
        $stmt->execute([$userId, $ip, $want]);
        if ($stmt->rowCount() !== 1) {
            $db->rollBack();
            return ['ok' => false, 'reason' => redeem_fail_reason($want)];
        }
        $sel = $db->prepare('SELECT amount, kind FROM redeem_codes WHERE code = ?');
        $sel->execute([$want]);
        $row = $sel->fetch();
        $amount = round((float)$row['amount'], 6);
        // kind=1 的卡密全额计入赠送额度；kind=0 全额计入充值额度（扣费优先扣赠送）
        billing_apply($userId, $amount, 'redeem', '卡密兑换 ' . $want, 'redeem', [
            'grant_part' => (int)$row['kind'] === 1 ? $amount : 0.0,
        ]);
        $db->commit();
    } catch (Throwable $e) {
        if ($db->inTransaction()) {
            $db->rollBack();
        }
        throw $e;
    }
    return ['ok' => true, 'amount' => $amount, 'code' => $want];
}

/** 兑换未成功时区分原因（供文案提示；已作废与已被他人使用要分开说） */
function redeem_fail_reason(string $code): string
{
    $stmt = db()->prepare('SELECT status FROM redeem_codes WHERE code = ?');
    $stmt->execute([$code]);
    $status = $stmt->fetchColumn();
    if ($status === false) {
        return 'not_found';
    }
    return (int)$status === 2 ? 'void' : 'used';
}
