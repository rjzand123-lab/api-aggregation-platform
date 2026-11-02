<?php
/**
 * DeepSeek 兼容余额接口：GET /user/balance
 * 官方响应形状（字段名与「字符串金额」写法都按 DeepSeek 文档，避免挂件解析不到）：
 *   {"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"110.00",
 *     "granted_balance":"10.00","topped_up_balance":"100.00"}]}
 * 站内明细（6 位小数精度）走 api/user.php?route=wallet，本接口只给挂件用的两位小数视图。
 */
declare(strict_types=1);

require_once __DIR__ . '/billing.php';

/** 读取某用户的钱包现值 */
function billing_wallet(int $userId): array
{
    $stmt = db()->prepare('SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?');
    $stmt->execute([$userId]);
    $row = $stmt->fetch();
    if (!$row) {
        return ['balance' => 0.0, 'granted' => 0.0];
    }
    
    // 检查赠送余额是否已过期
    $expireAt = $row['granted_expire_at'];
    $granted = (float)$row['granted_balance'];
    if ($expireAt !== null && strtotime($expireAt) < time()) {
        // 已过期，清零赠送余额
        $granted = 0.0;
        db()->prepare('UPDATE users SET granted_balance = 0 WHERE id = ?')->execute([$userId]);
    }
    
    return [
        'balance' => (float)$row['balance'], 
        'granted' => $granted,
        'granted_expire_at' => $row['granted_expire_at']
    ];
}

/** 单条币种余额：赠送之外的部分即充值余额 */
function balance_info(float $balance, float $granted): array
{
    return [
        'currency'          => 'CNY',
        'total_balance'     => billing_fmt($balance),
        'granted_balance'   => billing_fmt($granted),
        'topped_up_balance' => billing_fmt(max(0, $balance - $granted)),
    ];
}

/** 组装 /user/balance 响应体 */
function balance_api_payload(array $client): array
{
    if (billing_user_id($client) <= 0) {
        // 超级密钥不挂钱包：不受余额限制，故 is_available 恒真、金额报 0
        return ['is_available' => true, 'balance_infos' => [balance_info(0.0, 0.0)]];
    }
    $balance = (float)($client['user']['balance'] ?? 0);
    $granted = (float)($client['user']['granted_balance'] ?? 0);
    return [
        'is_available'  => $balance > 0 || !billing_enforced(),
        'balance_infos' => [balance_info($balance, $granted)],
    ];
}

/** 输出余额响应并结束请求 */
function balance_api_respond(array $client): never
{
    json_out(balance_api_payload($client));
}
