<?php
/**
 * 计费辅助函数：开关、用户ID、格式化、操作者名、费率匹配、计价、余额门
 * 被 common/billing.php require。
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';
// 峰谷判定与模型名归一：billing_price 依赖两者（见文件内 billing_price 注释）
require_once __DIR__ . '/billing-peak.php';
require_once __DIR__ . '/billing-model-canonical.php';
require_once __DIR__ . '/billing-family-price.php';

/**
 * 单价计价分母：price_rules 里存的是「元 / 每百万 token」。
 *
 * 历史上本系统存「元 / 每千 token」（厂商报价多为元/百万，折算成千是小数量级），
 * 2026-11-15 起全站统一为「元 / 每百万 token」：与厂商官方报价同一口径，看数字不用换算。
 * 迁移步骤 v46 已把 price_rules 存量数值 ×1000 一次性换算；此后改价一律按百万填。
 *
 * 禁止在别处再写 1000 / 1000000 字面量做计价除数——统一引用本常量，
 * 否则改口径时必然漏改一处而算错钱。
 */
const BILLING_TOKENS_PER_UNIT = 1000000;

/** 余额拦截开关：0=只记账不拦截（新装/升级默认，避免存量密钥因余额 0 被拒） 1=余额不足直接拒 */
function billing_enforced(): bool
{
    return setting_get('billing_enforce', '0') === '1';
}

/** 密钥绑定的用户ID；未绑定（超级密钥）返回 0，不参与余额体系 */
function billing_user_id(array $client): int
{
    return isset($client['user_id']) && $client['user_id'] !== null ? (int)$client['user_id'] : 0;
}

/** 金额显示串（对外按 DeepSeek 形状用 2 位，站内明细用 4 位） */
function billing_fmt(float $v, int $dec = 2): string
{
    return number_format($v, $dec, '.', '');
}

/** 流水操作者名：优先取当前登录管理员的会话名（登录路由写入）；无会话（CLI/定时任务）时从 admins 表取首个启用管理员；最终兜底 'admin'。网关扣费用 system，卡密兑换用 redeem */
function billing_operator(): string
{
    $name = (string)($_SESSION['admin_name'] ?? '');
    if ($name !== '') {
        return $name;
    }
    $stmt = db()->prepare('SELECT username FROM admins WHERE enabled = 1 ORDER BY id ASC LIMIT 1');
    $stmt->execute();
    $dbName = (string)$stmt->fetchColumn();
    return $dbName !== '' ? $dbName : 'admin';
}

/**
 * 本连接最近一次自增 INSERT 的主键（网关用它拿 request_logs.id 关联消费流水）。
 * 不能用 PDO::lastInsertId()：它返回「最后一个语句句柄」的 insert_id，
 * 而 log_request() 在 INSERT 之后还跑了若干 UPDATE，句柄一切换就返回 0。
 * MySQL 服务端的 LAST_INSERT_ID() 只被自增 INSERT 改写，不受后续 UPDATE 影响。
 */
function billing_last_insert_id(): int
{
    return (int)db()->query('SELECT LAST_INSERT_ID()')->fetchColumn();
}

/**
 * 匹配费率。三级优先级（分值必须拉开，不能同分靠 id 先后决定）：
 *   3=源+精确模型 > 2=全站+精确模型 > 1=源+通配* > 0=全站+通配*（source_id IS NULL 即全站）
 * 「全站精确模型」必须高于「源通配」：否则老的源通配规则会遮蔽模型级（全局）定价。
 * 同分仍取旧 id（ORDER BY id ASC）。
 *
 * 两处归一（2026-11-13）：
 *   1) 模型名先经 billing_model_canonical() 归一：deepseek-v4-flash /
 *      DeepSeek-V4.1-Flash(-1017) 等写法统一成 deepseek-flash，
 *      这样「一条规则覆盖同一模型的所有写法」成立（官方明确它们是同一模型）。
 *   2) 命中「通配」规则时用家族参考价自动覆盖（新增模型无需手工配价）；
 *   3) 单价按当前时段取：峰时用 input/output/cached_price，
 *      谷时若 *_offpeak 已配置则用之，否则回落到峰时价（向后兼容单价格式）。
 *      返回值仍是三字段平铺，billing_cost 无需感知峰谷。
 *
 * @return array|null null=该源+模型未配价，不计费
 */
function billing_price(int $sourceId, string $model): ?array
{
    if (!db_has_table('price_rules')) {
        return null;
    }
    $canon = billing_model_canonical($model);
    $stmt = db()->prepare(
        "SELECT model, input_price, output_price, cached_price,
                input_price_offpeak, output_price_offpeak, cached_price_offpeak,
                (source_id IS NOT NULL) * 1 + (model <> '*') * 2 AS score
         FROM price_rules
         WHERE enabled = 1 AND (source_id = ? OR source_id IS NULL) AND (model = ? OR model = '*')
         ORDER BY score DESC, id ASC LIMIT 1"
    );
    $stmt->execute([$sourceId, $canon]);
    $row = $stmt->fetch();
    if (!$row) {
        return null;
    }
    // 自动定价：命中的是「通配」规则（model='*'）时，若该模型属于已知家族，
    // 用家族参考价覆盖通配价——这样新增一个没见过的模型也会自动按家族定价，
    // 不必手工去费率页配置。家族表见 common/billing-family-price.php。
    if ((string)$row['model'] === '*') {
        $fam = billing_family_price($model);
        if ($fam !== null) {
            [$row['input_price'], $row['output_price'], $row['cached_price']] = $fam;
            $row['auto_family'] = true;
        }
    }

    // 谷时：优先取 *_offpeak；该列为 NULL 说明这条规则没有峰谷区分
    if (!billing_is_peak()) {
        foreach (['input', 'output', 'cached'] as $k) {
            $ok = $k . '_price_offpeak';
            if (isset($row[$ok]) && $row[$ok] !== null) {
                $row[$k . '_price'] = $row[$ok];
            }
        }
    }
    return $row;
}

/** 按 token 计价：输入不含命中缓存的部分，缓存部分走 cached_price（单价口径：元/每百万 token） */
function billing_cost(?array $price, array $tokens): float
{
    if ($price === null) {
        return 0.0;
    }
    $prompt = max(0, (int)($tokens['prompt'] ?? 0));
    $output = max(0, (int)($tokens['completion'] ?? 0));
    $cached = min($prompt, max(0, (int)($tokens['cached'] ?? 0)));
    $gross = ($prompt - $cached) * (float)$price['input_price']
           + $cached * (float)$price['cached_price']
           + $output * (float)$price['output_price'];
    return round($gross / BILLING_TOKENS_PER_UNIT, 6);
}

/**
 * 按当前费率反算「未命中/命中缓存/输出」三项金额（元）。
 * balance_logs 只存每笔总额，未存拆分；按 (source_id, model) 分组后用 price_rules
 * 现价反算。历史费率变更会使反算和 ≠ 流水总额，故按总额等比校准，保证分项之和=总额。
 * @return array{0:float,1:float,2:float} [未命中, 命中缓存, 输出]
 */
function billing_spend_parts(int $uid, ?string $since, float $total): array
{
    $sql = "SELECT source_id, model,
                   SUM(prompt_tokens) p, SUM(cached_tokens) cached, SUM(completion_tokens) c
            FROM balance_logs WHERE user_id = ? AND type = 'consume'"
         . ($since !== null ? ' AND created_at >= ?' : '') . ' GROUP BY source_id, model';
    $stmt = db()->prepare($sql);
    $stmt->execute($since !== null ? [$uid, $since] : [$uid]);
    $unc = $hit = $out = 0.0;
    foreach ($stmt->fetchAll() as $r) {
        $price = billing_price((int)$r['source_id'], (string)$r['model']);
        if ($price === null) {
            continue;
        }
        $p = (int)$r['p']; $cached = (int)$r['cached']; $c = (int)$r['c'];
        $unc += max(0, $p - $cached) * (float)$price['input_price'] / BILLING_TOKENS_PER_UNIT;
        $hit += $cached * (float)$price['cached_price'] / BILLING_TOKENS_PER_UNIT;
        $out += $c * (float)$price['output_price'] / BILLING_TOKENS_PER_UNIT;
    }
    $sum = $unc + $hit + $out;
    if ($sum > 0 && $total > 0 && abs($sum - $total) > 0.0000005) {
        $k = $total / $sum;
        $unc *= $k; $hit *= $k; $out *= $k;
    }
    return [$unc, $hit, $out];
}

/**
 * 请求前余额门。返回 null 放行；否则返回错误描述，由调用方按客户端协议成形响应。
 * balance 取自 user_by_id()（每请求查库、无缓存），是新鲜值；
 * quota_used 取自 auth_bearer 的缓存行（TTL 15s），故密钥封顶是软上限，最多滞后一个 TTL。
 */
function billing_gate(array $client): ?array
{
    if (!billing_enforced() || billing_user_id($client) <= 0) {
        return null;
    }
    $balance = (float)($client['user']['balance'] ?? 0);
    if ($balance <= 0) {
        return ['code' => 402, 'type' => 'insufficient_user_quota', 'message' => '余额不足，请充值后再试（当前 ' . billing_fmt($balance, 4) . ' 元）'];
    }
    $limit = (float)($client['quota_limit'] ?? 0);
    if ($limit > 0 && (float)($client['quota_used'] ?? 0) >= $limit) {
        return ['code' => 403, 'type' => 'quota_exceeded', 'message' => '本密钥累计消费已达上限 ' . billing_fmt($limit, 4) . ' 元，如需继续请联系管理员调整'];
    }
    return null;
}
