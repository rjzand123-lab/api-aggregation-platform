<?php
/**
 * 代理请求单次转发实现：cURL 转发、流式输出接管、错误归一
 * 由 common/proxy-request.php 加载；forward_request() 负责 WorkBuddy 401 刷新重试。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-record.php';

/**
 * 单次转发（不含 WorkBuddy 刷新重试逻辑）。
 * 语义与原先的 forward_request 完全一致，拆分出来只为让 401 兜底能安全重入。
 */
function forward_request_once(array $source, string $upstreamKey, array $body, bool $stream, string $outProtocol = 'chat', bool $repDetect = false, ?array &$usageRef = null): array
{
    // 每次尝试前清除首字节打点：换 Key / 401 兜底重入后，TTFT 应反映最终这次尝试
    stream_ttft_reset();
    // 质量诊断（P1）：attempt_count = 本次客户端请求实际打了几次上游
    // （换号/换源/400 清洗重试每次都会走到这里，因此就是真实的尝试次数）
    quality_record_attempt();
    $up = upstream_build_request($source, $upstreamKey, $body, $stream);
    $ch = curl_init($up['url']);
    $retryAfter = null;
    $location = ''; // 上游 3xx 的 Location
    $errBuf  = '';
    $isErr   = null;
    $repStopped = false;
    $streamErr  = null;
    $frSeen     = false;
    $streamMeta = [];
    $anthropicConverter = null;
    // 源开启「走代理」时，经全局代理转发（国内无法直连的上游）
    curl_apply_proxy($ch, $source);
    curl_setopt_array($ch, [
        CURLOPT_POST           => true,
        CURLOPT_POSTFIELDS     => $up['payload'],
        CURLOPT_HTTPHEADER     => $up['headers'],
        CURLOPT_RETURNTRANSFER => true,
        // 总时长上限：原来 300s（5 分钟）太久——上游若「接了连接但不回数据」，
        // 一条请求会白挂 5 分钟，换 key 还会再挂一轮，体感就是「彻底卡死」。
        CURLOPT_TIMEOUT        => 180,
        CURLOPT_CONNECTTIMEOUT => 10,
        // 停滞检测（关键）：连续 60 秒没有收到任何数据就主动断开。
        // 正常的长回答是「持续有字节」的，只会命中这条的是「上游挂着不回」。
        CURLOPT_LOW_SPEED_LIMIT => 1,
        CURLOPT_LOW_SPEED_TIME  => 60,
        // 安全：不跟随上游 30x 重定向，防止被重定向到内网/非预期地址（缩小 SSRF 面）
        CURLOPT_FOLLOWLOCATION => false,
        // 捕获 Retry-After 头（上游 429 时用于 429 挂起重试的等待间隔）
        CURLOPT_HEADERFUNCTION => function ($ch, $line) use (&$retryAfter, &$location): int {
            if (stripos($line, 'Retry-After:') === 0) {
                $v = trim(substr($line, 12));
                if (is_numeric($v)) {
                    $retryAfter = (int)$v;
                }
            }
            if (stripos($line, 'Location:') === 0) {
                $location = trim(substr($line, 9)); // 上游 3xx 的目标，用于给出可操作的报错
            }
            return strlen($line);
        },
    ]);
    if ($stream) {
        // 流式错误处理：4xx/5xx 的错误 body 不吐给客户端，缓存起来留给调用方作为错误信息
        // （否则客户端会把 JSON 错误当 SSE 数据解析/白等）。转换与复读检测见 proxy-stream-pipe.php。
        curl_setopt($ch, CURLOPT_WRITEFUNCTION, make_stream_writer(
            $source,
            $outProtocol,
            $usageRef,
            $errBuf,
            $isErr,
            $repStopped,
            $streamErr,
            $frSeen,
            $streamMeta,
            (string)($body['model'] ?? ''),
            $anthropicConverter,
            $repDetect
        ));
    }
    $respBody = curl_exec($ch);
    $httpCode = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $curlErr  = curl_error($ch);
    // 复读截断：WRITEFUNCTION 返回 0 会让 curl 报 "Failure writing output to destination"，
    // 这是主动截断而非上游失败——内容已通过 WRITEFUNCTION 输出完毕，应视为成功。
    if ($stream && !empty($repStopped)) {
        $respBody = true;
        $curlErr  = '';
    }
    // 流式错误时 respBody 为 true（WRITEFUNCTION 接管了输出），需用缓存的错误 body 覆盖
    if ($stream && $httpCode >= 400 && $errBuf !== '') {
        $respBody = $errBuf;
    }
    // PHP 8.0+ 句柄自动释放，无需 curl_close()

    if ($respBody === false) {
        if ($streamErr !== null && $streamErr !== '') {
            // 上游以 SSE error 事件收尾（HTTP 仍是 200）：按失败上报，避免客户端半截流白等
            return ['ok' => false, 'http' => $httpCode, 'body' => '', 'error' => $streamErr, 'retry_after' => $retryAfter, 'no_content' => stream_ttft_get() === null];
        }
        return ['ok' => false, 'http' => 0, 'body' => '', 'error' => '上游请求失败: ' . $curlErr, 'retry_after' => $retryAfter];
    }
    // 上游以 SSE error 事件收尾（HTTP 仍是 200，正文未产出任何内容）：
    // 必须按失败上报，否则会记成成功、客户端拿到一条「错误文本」当回答。
    if ($stream && $streamErr !== null && $streamErr !== '') {
        // no_content=true 表示「一个字节都没发给客户端」(TTFT 未打点)，此时换账号/换源重试是安全的；
        // 已经输出过部分内容时保持 false，绝不允许透明切换（否则客户端会收到两份拼接的回答）。
        return ['ok' => false, 'http' => $httpCode, 'body' => '', 'error' => $streamErr, 'retry_after' => $retryAfter, 'no_content' => stream_ttft_get() === null];
    }
    // 流式传输中途断开（已收到响应头但 body 未传完）：必须标记失败，否则客户端收到半截 SSE
    // 却无 [DONE] 会白等到自身超时断开（表现为"请求自动结束"）。复读截断已清空 $curlErr，不误判。
    if ($stream && $curlErr !== '' && $httpCode > 0) {
        return ['ok' => false, 'http' => $httpCode, 'body' => (string)$errBuf, 'error' => '上游传输中断: ' . $curlErr, 'retry_after' => $retryAfter, 'no_content' => stream_ttft_get() === null];
    }
    // 流式成功时 $respBody 为 bool true（输出已由 WRITEFUNCTION 接管），归一为空串；
    // 流式失败时它是缓存的上游错误 body，必须带回给调用方透传。
    $rawBody = is_string($respBody) ? $respBody : '';
    // 错误响应用**原始 body**：转成 chat.completion 会把上游原因（400 的 message、
    // Trae 的 SSE error 帧）洗成一条空回复，客户端与日志都看不出真因。
    if ($httpCode >= 300 && $httpCode < 400) {
        // 3xx 不能当成功：中转站不跟随重定向（安全策略），原样返回空壳会被记成「成功回答」。
        $msg = '上游返回重定向 HTTP ' . $httpCode . ($location !== '' ? '，目标：' . $location : '')
            . '。请把该源的上游完整 URL 改成最终地址（常见原因：少了末尾路径，或地址被换成 http）。';
        return ['ok' => false, 'http' => $httpCode, 'body' => $rawBody, 'error' => $msg, 'retry_after' => $retryAfter];
    }
    if ($httpCode >= 400) {
        return ['ok' => false, 'http' => $httpCode, 'body' => $rawBody, 'error' => '上游返回 HTTP ' . $httpCode, 'retry_after' => $retryAfter];
    }
    $raw = upstream_response_to_chat($source, $rawBody);
    // 非流式：上游可能 HTTP 200 + 错误信封（Trae/Qoder/iFlow 等），必须按失败上报
    if (!$stream) {
        $j = json_decode($raw, true);
        if (is_array($j) && is_string($j['error']['message'] ?? null) && $j['error']['message'] !== '') {
            return ['ok' => false, 'http' => $httpCode, 'body' => $rawBody,
                'error' => (string)$j['error']['message'], 'retry_after' => $retryAfter];
        }
    }
    // Anthropic 源兜底：流结束时刷新残留缓冲并补末帧（如果上游漏发 message_stop）
    if ($stream && $anthropicConverter !== null) {
        $flushed = $anthropicConverter('');
        if ($flushed !== '') {
            echo $flushed;
            if (ob_get_level() > 0) {
                ob_flush();
            }
            flush();
        }
    }
    // chat 客户端兜底：流式成功但从未见过 finish_reason 帧（上游漏发且未发 [DONE]），补合成末帧 + [DONE]
    if ($stream && $outProtocol === 'chat' && !$frSeen) {
        require_once __DIR__ . '/proxy-stream-pipe.php';
        echo chat_final_chunk($streamMeta, $usageRef);
        echo "data: [DONE]\n\n";
        if (ob_get_level() > 0) {
            ob_flush();
        }
        flush();
    }
    // 应用层错误信封兜底：部分反代上游在 HTTP 200 里回 {"error":...} 或 {"status":"434","msg":...}
    // （如 iFlow 无效 Key）。这类响应不是 completion，必须当失败处理——否则会被记成成功、
    // 不触发备源切换与源冷却，客户端也拿不到错误。归一时已改写成 OpenAI error 形状。
    if (!$stream && $httpCode >= 200 && $httpCode < 300) {
        $decoded = json_decode($raw, true);
        if (is_array($decoded) && isset($decoded['error']) && !isset($decoded['choices'])) {
            $msg = is_array($decoded['error'])
                ? (string)($decoded['error']['message'] ?? '上游返回错误')
                : (string)$decoded['error'];
            return ['ok' => false, 'http' => $httpCode, 'body' => $raw, 'error' => $msg, 'retry_after' => $retryAfter];
        }
    }
    return ['ok' => true, 'http' => $httpCode, 'body' => $raw, 'error' => '', 'retry_after' => $retryAfter];
}
