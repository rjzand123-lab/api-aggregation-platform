<?php
/**
 * WorkBuddy 积分余额查询：个人版套餐列表 + 企业版单周期额度
 * 由 common/workbuddy-billing.php 加载；依赖其 workbuddy_billing_call() 计费请求底座。
 */
declare(strict_types=1);

/**
 * 查询积分余额。
 *
 * @return array{ok:bool,total:int|float|null,accounts:array,error:string,raw:array|null}
 *         total=null 表示「上游返回了但我们没看懂」，绝不冒充 0
 */
function workbuddy_fetch_credits(array $cred): array
{
    $ent = (string)($cred['enterpriseId'] ?? '');
    // 企业号（仅国区）走单周期额度接口
    if ($ent !== '' && workbuddy_region((string)($cred['domain'] ?? '')) === 'cn') {
        return workbuddy_fetch_enterprise_credits($cred, $ent);
    }

    $now = new DateTimeImmutable('now', new DateTimeZone('Asia/Shanghai'));
    $fmt = static fn(DateTimeImmutable $d): string => $d->format('Y-m-d H:i:s');
    $r = workbuddy_billing_call('/v2/billing/meter/get-user-resource', $cred, [
        'PageNumber'               => 1,
        'PageSize'                 => 100,
        'ProductCode'              => 'p_tcaca',
        'Status'                   => [0, 3],
        'PackageEndTimeRangeBegin' => $fmt($now),
        'PackageEndTimeRangeEnd'   => $fmt($now->modify('+3185136 seconds')),
    ]);
    if (!$r['ok']) {
        return ['ok' => false, 'total' => null, 'accounts' => [], 'error' => $r['err'] !== '' ? $r['err'] : ('上游拒绝：' . ($r['msg'] !== '' ? $r['msg'] : 'HTTP ' . $r['http'])), 'raw' => null];
    }
    // 信封是多层嵌套：data.Response.Data.Accounts
    $wrapper  = $r['data'];
    $response = is_array($wrapper['Response'] ?? null) ? $wrapper['Response'] : [];
    $inner    = is_array($response['Data'] ?? null) ? $response['Data'] : [];
    $rawList  = is_array($inner['Accounts'] ?? null) ? $inner['Accounts'] : [];

    $accounts = [];
    $total    = 0;
    foreach ($rawList as $raw) {
        if (!is_array($raw)) {
            continue;
        }
        $num  = static fn(string $k): float => isset($raw[$k]) && is_numeric($raw[$k]) ? (float)$raw[$k] : 0.0;
        $size = $num('CycleCapacitySize');
        $cycleRemain = $num('CycleCapacityRemain');
        $cycleUsed   = $num('CycleCapacityUsed');
        if ($size > 0) {
            // 逐套餐 clamp 后再相加：先加总再 clamp 会让一个异常负值扣掉别家的额度
            $remain = min(max($cycleRemain, 0), $size);
            $used   = $size - $remain;
            if ($cycleUsed > $used) {
                $used = $cycleUsed;
                if ($size >= $used) {
                    $remain = $size - $used;
                }
            }
        } elseif ($cycleRemain > 0 || $cycleUsed > 0) {
            $remain = max($cycleRemain, 0);
        } else {
            $remain = max($num('CapacityRemain'), 0);
        }
        $total += $remain;
        $accounts[] = [
            'packageName' => is_string($raw['PackageName'] ?? null) && $raw['PackageName'] !== '' ? $raw['PackageName'] : '(未命名)',
            'remain'      => $remain,
            'size'        => $size > 0 ? $size : $num('CapacitySize'),
        ];
    }
    return ['ok' => true, 'total' => $total, 'accounts' => $accounts, 'error' => '', 'raw' => $inner];
}

/**
 * 企业号积分（单周期额度）。
 *
 * 官方两处调用点对字段拼写不一致（limitNum/credit vs limit_num/used_num），
 * 这里两种都接受；**一个都认不出时报错而不是返回 0**——
 * 把「没看懂」渲染成 0 会让人以为额度用光了。
 */
function workbuddy_fetch_enterprise_credits(array $cred, string $ent): array
{
    $r = workbuddy_billing_call('/v2/billing/meter/get-enterprise-resource', $cred, []);
    if (!$r['ok']) {
        return ['ok' => false, 'total' => null, 'accounts' => [], 'error' => $r['err'] !== '' ? $r['err'] : ('上游拒绝：' . ($r['msg'] !== '' ? $r['msg'] : 'HTTP ' . $r['http'])), 'raw' => null];
    }
    $d = $r['data'];
    $pick = static function (array $d, array $keys): ?float {
        foreach ($keys as $k) {
            if (isset($d[$k]) && is_numeric($d[$k])) {
                return (float)$d[$k];
            }
        }
        return null;
    };
    $limit  = $pick($d, ['limitNum', 'limit_num', 'LimitNum']);
    $used   = $pick($d, ['usedNum', 'used_num', 'UsedNum']);
    $remain = $pick($d, ['remainNum', 'remain_num', 'RemainNum', 'credit']);
    if ($remain === null && $limit !== null && $used !== null) {
        $remain = max($limit - $used, 0);
    }
    if ($remain === null) {
        return ['ok' => false, 'total' => null, 'accounts' => [], 'error' => '上游返回了无法识别的企业额度结构', 'raw' => $d];
    }
    return [
        'ok'       => true,
        'total'    => $remain,
        'accounts' => [['packageName' => '企业周期额度', 'remain' => $remain, 'size' => $limit ?? 0]],
        'error'    => '',
        'raw'      => $d,
    ];
}
