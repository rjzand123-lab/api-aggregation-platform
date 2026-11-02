<?php
/**
 * 每日签到：配置读取、今日状态、执行签到入账
 * 配置存 settings 表（管理员在系统设置页配置）：
 *   checkin_enabled 签到开关 '1'/'0'
 *   checkin_min / checkin_max 签到随机金额区间（元，0=<生效下限由开关控制）
 * 防重复：user_checkins 表 (user_id, check_date) 唯一约束，并发重复签到靠唯一键冲突兜底
 * 入账：走 billing_credit，全额计入赠送额度（与后台赠送语义一致，扣费优先扣赠送）
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/billing.php';

/** 签到是否开启 */
function checkin_enabled(): bool
{
    return setting_get('checkin_enabled', '0') === '1';
}

/** 签到金额区间 [min,max]，返回 [float,float]（未配置时 [0,0]） */
function checkin_range(): array
{
    $min = (float)setting_get('checkin_min', '0');
    $max = (float)setting_get('checkin_max', '0');
    return [min($min, $max), max($min, $max)];
}

/**
 * 今日是否已签到（本地日期）。
 * @return array|null 已签到返回 ['amount'=>float]，未签到返回 null
 */
function checkin_today(int $userId): ?array
{
    $stmt = db()->prepare('SELECT amount FROM user_checkins WHERE user_id = ? AND check_date = CURDATE()');
    $stmt->execute([$userId]);
    $amt = $stmt->fetchColumn();
    return $amt === false ? null : ['amount' => (float)$amt];
}

/**
 * 执行签到。返回：
 *   ['ok'=>true, 'amount'=>float]           签到成功（含本次随机金额）
 *   ['ok'=>false, 'reason'=>'disabled'|'done'|'invalid'] 签到不可用/已签/金额区间非法
 * 并发防重靠唯一键：插入冲突（23000）时按已签到处理。
 */
function checkin_do(int $userId): array
{
    if (!checkin_enabled()) {
        return ['ok' => false, 'reason' => 'disabled'];
    }
    [$min, $max] = checkin_range();
    if ($min <= 0 || $max <= 0) {
        return ['ok' => false, 'reason' => 'invalid'];
    }
    // 金额区间内随机（保留 2 位小数）
    $rand = $min + mt_rand(0, (int)round(($max - $min) * 100)) / 100;
    $amount = round($rand, 2);
    if ($amount < $min || $amount > $max) {
        $amount = $max; // 浮点边界兜底
    }

    // 签到记录与入账同一事务：入账失败则回滚签到记录，避免“已签到但未到账”的状态不一致
    $db = db();
    $db->beginTransaction();
    try {
        $db->prepare('INSERT INTO user_checkins (user_id, check_date, amount) VALUES (?, CURDATE(), ?)')
           ->execute([$userId, $amount]);
        billing_credit($userId, $amount, $amount, 'grant', '每日签到', 'system');
        $db->commit();
    } catch (\Throwable $e) {
        if ($db->inTransaction()) { $db->rollBack(); }
        if ($e instanceof \PDOException && $e->getCode() === '23000') {
            return ['ok' => false, 'reason' => 'done']; // 唯一键冲突：今天已签
        }
        throw $e;
    }
    return ['ok' => true, 'amount' => $amount];
}