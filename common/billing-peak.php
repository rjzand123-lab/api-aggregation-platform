<?php
/**
 * 计费峰谷判定（DeepSeek 官方口径）
 *
 * 官方规则（api-docs.deepseek.com/zh-cn/quick_start/pricing）：
 *   空闲时段价格 = 高峰时段价格的一半。
 *   高峰时段 = 北京时间 周一至周五（不含中国法定节假日）9:00-12:00、14:00-18:00。
 *   其余时段（含周末、法定节假日全天）均为空闲时段。
 *
 * 为什么单独成文件：峰谷判定是「纯时间函数 + 一份节假日表」，与计价、扣费、
 * 规则匹配都无关；独立后便于单测，也避免 billing-helpers 继续膨胀。
 *
 * 节假日表：settings.billing_holidays 存逗号分隔的 YYYY-MM-DD（北京时间日期）。
 *   官方节假日每年由国务院公布，无法从代码推导，故做成可配置项；
 *   留空 = 只按周一至周五判定（法定节假日当天会误判为高峰，需管理员补录）。
 *
 * 关联：common/billing-helpers.php（billing_price 据此在峰/谷两套单价间切换）
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';

/** 高峰时段的小时区间（北京时间，含左不含右）：9-12 与 14-18 */
const BILLING_PEAK_HOURS = [[9, 12], [14, 18]];

/**
 * 法定节假日表（YYYY-MM-DD）。逗号分隔，读 settings 并做进程内缓存。
 * 非法格式的项直接忽略，不影响判定。
 *
 * @return array<string,true> 形如 ['2026-10-01' => true]
 */
function billing_holidays(): array
{
    static $set = null;
    if ($set !== null) {
        return $set;
    }
    $set = [];
    $raw = (string)setting_get('billing_holidays', '');
    if ($raw !== '') {
        foreach (preg_split('/[\s,，]+/u', $raw) ?: [] as $d) {
            $d = trim($d);
            // 严格校验日期，避免脏数据把某天误判成节假日
            if (preg_match('/^\d{4}-\d{2}-\d{2}$/', $d) && checkdate((int)substr($d, 5, 2), (int)substr($d, 8, 2), (int)substr($d, 0, 4))) {
                $set[$d] = true;
            }
        }
    }
    return $set;
}

/**
 * 给定时刻是否处于高峰时段（北京时间）。
 * @param int|null $ts Unix 时间戳；null = 当前时刻
 */
function billing_is_peak(?int $ts = null): bool
{
    $ts = $ts ?? time();
    // 站点时区由 bootstrap 设定为 Asia/Shanghai；这里显式用该时区，
    // 避免 CLI/cron 场景下 default_timezone 未设导致判定偏移。
    try {
        $dt = new DateTimeImmutable('@' . $ts);
        $dt = $dt->setTimezone(new DateTimeZone('Asia/Shanghai'));
    } catch (Throwable $e) {
        return false;
    }
    $dow = (int)$dt->format('N'); // 1=周一 … 7=周日
    if ($dow >= 6) {
        return false; // 周末全天空闲
    }
    if (isset(billing_holidays()[$dt->format('Y-m-d')])) {
        return false; // 法定节假日的对应调休日按官方口径为「空闲」
    }
    $hm = (int)$dt->format('G') * 60 + (int)$dt->format('i');
    foreach (BILLING_PEAK_HOURS as [$from, $to]) {
        if ($hm >= $from * 60 && $hm < $to * 60) {
            return true;
        }
    }
    return false;
}

/** 当前计费时段的可读名（日志/调试用） */
function billing_period_label(?int $ts = null): string
{
    return billing_is_peak($ts) ? 'peak' : 'offpeak';
}
