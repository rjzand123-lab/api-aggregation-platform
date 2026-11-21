<?php
/**
 * 流式帧工具：chat SSE 的解析、客户端协议出口转换、末帧合成。
 *
 * 从 proxy-stream-pipe.php 拆出（原文件超过 200 行的既有违规）。
 * 这里只放「纯函数」——不持有状态、不发 IO，便于单测；
 * 状态机（make_stream_writer 的闭包）仍留在 proxy-stream-pipe.php。
 *
 * 关联：proxy-stream-pipe.php（require 本文件）、proxy-utils.php（SSE 解析原语）、
 *       responses.php（responses 协议出口转换）。
 */
declare(strict_types=1);

require_once __DIR__ . '/proxy-utils.php';
require_once __DIR__ . '/responses.php';
require_once __DIR__ . '/quality-record.php'; // 质量诊断（finish_reason / 工具调用个数）

/** 选出「chat SSE → 客户端协议」出口转换器；chat 客户端无需转换 */
function stream_client_converter(string $outProtocol, string $modelHint): ?callable
{
    if ($outProtocol === 'responses') {
        return responses_stream();
    }
    if ($outProtocol === 'anthropic') {
        return chat_stream_to_anthropic($modelHint);
    }
    return null;
}

/**
 * 结束流：让出口转换器补发收尾事件。
 * chat 客户端：若从未见过 finish_reason 帧，先补合成末帧再 [DONE]，
 * 避免严格客户端（Vercel AI SDK v2 等）报 "Stream ended without finish_reason"。
 */
function stream_finish(?callable $toClient, bool &$frSeen, ?array $streamMeta, ?array $usageRef): void
{
    // chat 客户端兜底：没出现过 finish_reason 时先补一帧
    if ($toClient === null && !$frSeen) {
        echo chat_final_chunk($streamMeta, $usageRef);
        $frSeen = true;
    }
    if ($toClient !== null) {
        $toClient("data: [DONE]\n\n");
        return;
    }
    echo "data: [DONE]\n\n";
}

/**
 * 扫描 chat SSE 帧：记录是否出现非空 finish_reason、帧元信息（id/created/model），
 * 并检测是否存在独立的 [DONE] 帧。供 chat 客户端流结束兜底用。
 */
function stream_scan_chat(string $chunk, bool &$frSeen, array &$streamMeta, bool &$doneSeen): void
{
    foreach (explode("\n", $chunk) as $line) {
        $line = trim($line);
        if (strncmp($line, 'data:', 5) !== 0) {
            continue;
        }
        $data = trim(substr($line, 5));
        if ($data === '') {
            continue;
        }
        if ($data === '[DONE]') {
            $doneSeen = true;
            continue;
        }
        $j = json_decode($data, true);
        if (!is_array($j)) {
            continue;
        }
        if (isset($j['id'])) {
            $streamMeta['id'] = (string)$j['id'];
        }
        if (isset($j['created'])) {
            $streamMeta['created'] = (int)$j['created'];
        }
        if (isset($j['model'])) {
            $streamMeta['model'] = (string)$j['model'];
        }
        $choice = $j['choices'][0] ?? null;
        if (is_array($choice) && isset($choice['finish_reason']) && $choice['finish_reason'] !== null && $choice['finish_reason'] !== '') {
            $frSeen = true;
            // 质量诊断（P1）：记录真实结束原因，事后可区分「正常 stop」与「被截断 length」
            quality_record_finish((string)$choice['finish_reason']);
        }
        // 质量诊断（P1）：流式工具调用按 index 计数（同一 index 会分多帧增量，取最大 index+1）
        $deltaTc = is_array($choice) ? ($choice['delta']['tool_calls'] ?? null) : null;
        if (is_array($deltaTc)) {
            $maxIdx = -1;
            foreach ($deltaTc as $k => $tc) {
                $maxIdx = max($maxIdx, is_array($tc) && isset($tc['index']) ? (int)$tc['index'] : (int)$k);
            }
            quality_record_tool_calls($maxIdx + 1);
        }
    }
}

/** 合成 chat 流式末帧（finish_reason + 可选 usage），给上游漏发末帧的 chat 流兜底 */
function chat_final_chunk(?array $streamMeta, ?array $usage): string
{
    $m = $streamMeta ?? [];
    $obj = [
        'id'      => (string)($m['id'] ?? ('chatcmpl-' . bin2hex(random_bytes(6)))),
        'object'  => 'chat.completion.chunk',
        'created' => (int)($m['created'] ?? time()),
        'model'   => (string)($m['model'] ?? ''),
        'choices' => [['index' => 0, 'delta' => (object)[], 'finish_reason' => 'stop']],
    ];
    if (is_array($usage)) {
        $obj['usage'] = $usage;
    }
    return 'data: ' . json_encode($obj, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . "\n\n";
}
