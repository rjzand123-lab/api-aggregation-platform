<?php
/**
 * 模型质量保障：诊断列的落库形态（P1）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 12.1 A 组与第 16 章 P1。
 * 从 common/proxy-logger.php 拆出（该文件已接近 200 行上限），职责单一：
 * 把请求内诊断袋（common/quality-record.php）转成「列名 => 绑定值」。
 *
 * 三条约束：
 *   1. 开关 settings.quality_log_fields=0 时返回空数组，INSERT 完全不提这些列
 *      （不想要诊断时，落库语句与改造前一致）；
 *   2. NOT NULL 的计数列缺省补 0、可空列缺省补 NULL，避免严格模式下插入失败；
 *   3. 文本按列宽裁剪——日志写入绝不能因为超长值抛 1406 而连累已发出的响应。
 *
 * 关联：common/quality-record.php（收集器）、common/proxy-logger.php（调用方）。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-record.php';

/**
 * 组装质量诊断列的落库值。
 * @param array $extra 调用方可直接覆盖的键（如按响应状态回填的值）
 * @return array<string,mixed> 列名 => 绑定值；开关关闭时为空数组
 */
function log_request_quality_fields(array $extra = []): array
{
    if (!quality_log_enabled()) {
        return [];
    }
    $snap = array_merge(quality_record_snapshot(), $extra);
    // NOT NULL DEFAULT 0 的计数列：缺省补 0（传 NULL 会在严格模式下失败）
    // 必须与 migrate-quality.php 里 NOT NULL DEFAULT 0 的列保持一致：
    // 漏一列就会因「Column cannot be null」让整条日志 INSERT 失败（已实测踩过）。
    $notNullCounters = [
        'messages_count', 'tools_count', 'tool_calls_count', 'prompt_chars_sent',
        'trim_applied', 'trimmed_messages_count', 'attempt_count',
        'model_identity_changed', 'reasoning_content_stripped',
    ];
    $out = [];
    foreach ($snap as $col => $val) {
        if (in_array($col, $notNullCounters, true)) {
            $out[$col] = max(0, (int)($val ?? 0));
            continue;
        }
        // 可空文本列：空串等同「未记录」（列语义 NULL=未知），按列宽裁剪防 1406
        if ($val === null || $val === '') {
            $out[$col] = null;
            continue;
        }
        $max = in_array($col, ['parameter_profile', 'protocol_findings'], true) ? 191 : 100;
        $out[$col] = mb_substr((string)$val, 0, $max, 'UTF-8');
    }
    return $out;
}