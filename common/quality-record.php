<?php
/**
 * 模型质量保障：诊断字段收集器（请求内内存袋）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 16 章 P1（可观测性，零行为变化）。
 *
 * 职责：各模块（A 上下文 / B 身份 / C 协议 / D 参数 / E 响应）在请求链路上调用本文件
 *       的 setter 把诊断值写进一个请求级数组；response-handler → proxy-logger 落库时
 *       一次性取出（quality_record_snapshot），与现有 INSERT 同一条语句写入，不额外查库。
 *
 * 性能红线（第 10 章）：全部纯内存赋值，O(1)，不读写 DB/Redis，不阻塞流式首字节。
 * 开关：settings.quality_log_fields（默认 1）。为 0 时 setter 直接返回，
 *       连内存赋值都不做（老代码路径开销为 0）。
 *
 * 关联：common/quality-config.php（开关）、common/proxy-logger.php（落库）、
 *       v1/index.php 与 v1/response-handler.php（写入方）、各模块实现文件。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-config.php';

/** 允许落库的诊断列白名单：任何不在表内的键一律丢弃，防止拼错列名导致 INSERT 失败 */
function quality_record_columns(): array
{
    return [
        'upstream_model', 'messages_count', 'tools_count', 'tool_calls_count',
        'prompt_chars_sent', 'trim_applied', 'trimmed_messages_count', 'attempt_count',
        'finish_reason', 'protocol_in', 'protocol_out', 'model_identity_changed',
        'identity_change_reason', 'parameter_profile', 'reasoning_content_stripped',
        'protocol_findings', 'response_state',
    ];
}

/** 请求内诊断袋（静态变量随请求结束复位，不跨请求串味） */
function quality_record_bag(?array $set = null): array
{
    static $bag = [];
    if ($set !== null) {
        $bag = $set;
    }
    return $bag;
}

/**
 * 合并写入诊断字段（只接受白名单列；未知键静默丢弃）。
 * @param array<string,int|string|null> $patch 列名 => 值
 */
function quality_record(array $patch): void
{
    if (!quality_log_enabled()) {
        return;
    }
    $allow = quality_record_columns();
    $bag = quality_record_bag();
    foreach ($patch as $k => $v) {
        if (!in_array($k, $allow, true)) {
            continue;
        }
        $bag[$k] = $v;
    }
    quality_record_bag($bag);
}

/** 读取单个诊断字段（未设置返回 null） */
function quality_record_get(string $key): int|string|null
{
    return quality_record_bag()[$key] ?? null;
}

/** 上游尝试次数 +1（每次真正发出上游请求计一次，含换号/换源重试） */
function quality_record_attempt(): void
{
    if (!quality_log_enabled()) {
        return;
    }
    $bag = quality_record_bag();
    $bag['attempt_count'] = (int)($bag['attempt_count'] ?? 0) + 1;
    quality_record_bag($bag);
}

/** 记录结束原因（stop/length/tool_calls…）；空值不覆盖已有值 */
function quality_record_finish(?string $fr): void
{
    if ($fr === null || $fr === '') {
        return;
    }
    quality_record(['finish_reason' => mb_substr($fr, 0, 32, 'UTF-8')]);
}

/** 记录响应中的工具调用个数（取本次最大值，避免多帧重复累加失真） */
function quality_record_tool_calls(int $n): void
{
    if ($n <= 0) {
        return;
    }
    $prev = (int)(quality_record_get('tool_calls_count') ?? 0);
    if ($n > $prev) {
        quality_record(['tool_calls_count' => $n]);
    }
}

/** 记录响应状态（五类状态标签，见 common/response-state.php） */
function quality_record_state(string $state): void
{
    quality_record(['response_state' => mb_substr($state, 0, 32, 'UTF-8')]);
}

/**
 * 落库用快照：补齐未设置列的默认值，保证 INSERT 字段集合恒定。
 * 返回的键与 quality_record_columns() 完全一致。
 */
function quality_record_snapshot(): array
{
    $bag = quality_record_bag();
    $out = [];
    foreach (quality_record_columns() as $col) {
        $out[$col] = $bag[$col] ?? null;
    }
    return $out;
}

/** 清空诊断袋（同一进程内重复处理多请求的 CLI/测试场景显式复位用） */
function quality_record_reset(): void
{
    quality_record_bag([]);
}