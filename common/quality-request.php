<?php
/**
 * 模型质量保障：请求侧诊断采集（P1）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 4 章钩子点 ③⑤⑦⑧ 与 12.1 A 组。
 * 把「从请求体/上游体能直接算出来的诊断值」集中在这里，v1 主链路只调用一次，
 * 避免主干控制流里堆诊断代码（设计红线 2.1：模块都是插入式的）。
 *
 * 全部为 O(n) 一次遍历或纯内存赋值，不查库、不查 Redis（第 10 章性能红线）。
 *
 * 关联：common/quality-record.php（内存袋）、v1/index.php（调用方）、
 *       common/context-budget.php（P3 裁剪后由 quality_hook_upstream 统一覆盖 prompt_chars_sent / upstream_model）。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-record.php';
require_once __DIR__ . '/request_helpers.php'; // prompt_chars()

/**
 * 记录入站请求结构（协议归一之后调用）。
 *
 * @param array  $body       已归一为 chat 形状的请求体
 * @param string $protocolIn 客户端协议：chat / responses / anthropic
 */
function quality_record_request(array $body, string $protocolIn): void
{
    if (!quality_log_enabled()) {
        return;
    }
    $msgs = $body['messages'] ?? [];
    $tools = $body['tools'] ?? [];
    quality_record([
        'protocol_in'    => $protocolIn,
        'messages_count' => is_array($msgs) ? count($msgs) : 0,
        // tools 已被 normalize_tools 归一为列表；字典形态（name=>def）也在这里兜住
        'tools_count'    => is_array($tools) ? count($tools) : 0,
    ]);
}

/**
 * 记录真正发往上游的形态（request-prep / 上下文裁剪之后调用）。
 *
 * @param array $source       实际使用的源
 * @param array $upstreamBody 实际发往上游的请求体
 */
function quality_record_upstream(array $source, array $upstreamBody): void
{
    if (!quality_log_enabled()) {
        return;
    }
    $proto = strtolower(trim((string)($source['protocol'] ?? 'openai')));
    quality_record([
        // 模型身份四元组的第三段：model_map 映射后的上游模型名（模块 B，P4 再补齐其余两段）
        'upstream_model'   => mb_substr(trim((string)($upstreamBody['model'] ?? '')), 0, 100, 'UTF-8'),
        'protocol_out'     => mb_substr($proto === '' ? 'openai' : $proto, 0, 16, 'UTF-8'),
        // 裁剪后实际发送的字符数（修正设计 G9：历史 prompt_chars 记的是裁剪前）
        'prompt_chars_sent' => prompt_chars($upstreamBody),
    ]);
}