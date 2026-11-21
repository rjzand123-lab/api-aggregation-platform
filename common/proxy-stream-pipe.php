<?php
/**
 * 流式转发管道：[上游协议 → chat SSE] → [chat SSE → 客户端协议]
 * 两侧都可能是恒等透传：OpenAI 源 + chat 客户端时逐字节直吐（与抽取前行为一致）。
 * 复读检测与 usage 捕获统一作用在 chat 帧上。
 */
declare(strict_types=1);

require_once __DIR__ . '/proxy-upstream.php';
require_once __DIR__ . '/proxy-repetition.php';
require_once __DIR__ . '/proxy-utils.php';
require_once __DIR__ . '/responses.php';

require_once __DIR__ . '/stream-frames.php';


/**
 * 构造 CURLOPT_WRITEFUNCTION 回调。
 * @param string|null $streamErr 引用：上游流内以 error 事件终止时写入原因（HTTP 已是 200，只能靠中断上报）
 * @param bool $frSeen 引用：是否已向客户端输出过带非空 finish_reason 的帧（chat 客户端兜底判定）
 * @param array $streamMeta 引用：最近帧的 id/created/model，供合成末帧复用
 * @param callable|null $anthropicConverterRef 引用：返回 Anthropic 转换器闭包，供流结束时刷新残留缓冲
 * @param bool $repDetect 密钥级复读熔断开关：true 才挂载复读检测（检测到模型复读死循环时强制截断输出）
 */
function make_stream_writer(
    array $source,
    string $outProtocol,
    ?array &$usageRef,
    string &$errBuf,
    ?bool &$isErr,
    bool &$repStopped,
    ?string &$streamErr,
    bool &$frSeen,
    array &$streamMeta,
    string $modelHint,
    ?callable &$anthropicConverterRef = null,
    bool $repDetect = false
): callable {
    require_once __DIR__ . '/anthropic-stream-in.php';
    // Qoder 的回程是双层 SSE 信封，必须先翻成标准 chat 帧再走下面的通用管道。
    // 按需加载：只有本渠道的流式请求才会引入该文件。
    if (upstream_is_qoder($source)) {
        require_once __DIR__ . '/qoder-stream.php';
    }
    // Kiro 回程是 AWS Event Stream 二进制帧，同样先翻成 chat SSE 再走通用管道。
    if (upstream_is_kiro($source)) {
        require_once __DIR__ . '/kiro-stream.php';
    }
    // Gemini CLI 回程是 Code Assist 的 SSE（每帧包一层 response），同样先翻成 chat SSE。
    if (upstream_is_geminicli($source)) {
        require_once __DIR__ . '/geminicli-stream.php';
    }
    // Trae 回程是 agent SSE 事件流（event: output/done...），同样先翻成 chat SSE。
    if (upstream_is_trae($source)) {
        require_once __DIR__ . '/trae-stream.php';
    }
    $toChat = upstream_is_anthropic($source)
        ? anthropic_stream_to_chat($streamErr)
        : (upstream_is_qoder($source) ? qoder_stream_to_chat($streamErr)
            : (upstream_is_kiro($source) ? kiro_stream_to_chat($streamErr, $modelHint)
                : (upstream_is_geminicli($source) ? geminicli_stream_to_chat($streamErr, $modelHint)
                    : (upstream_is_trae($source) ? trae_stream_to_chat($streamErr, $modelHint) : null))));
    if ($toChat !== null) {
        $anthropicConverterRef = $toChat;
    }
    $toClient = stream_client_converter($outProtocol, $modelHint);
    // iFlow 等渠道在流式请求下也可能回「HTTP 200 + 应用层 JSON 错误信封」（如无效 Key 返回
    // {"status":"434","msg":"Invalid apiKey"}）。这类响应不是 SSE，若不拦截会被原样透传给
    // 客户端，表现为「流式请求返回一坨 JSON」。这里按首字节是 '{' 判为错误帧并中断。
    $appErrGuard = upstream_is_iflow($source);
    if ($appErrGuard) {
        require_once __DIR__ . '/iflow-upstream.php'; // iflow_stream_error()
    }
    // 复读熔断为密钥级开关：默认关闭（原样透传，避免误伤 MD 表格/代码块等重复结构），仅开启的密钥才挂载检测器
    $repDetector = $repDetect ? repetition_detector($repStopped) : null;

    return function ($ch, $chunk) use ($appErrGuard, $toChat, $toClient, $repDetector, &$usageRef, &$errBuf, &$isErr, &$streamErr, &$frSeen, &$streamMeta): int {
        $len = strlen((string)$chunk);
        if ($isErr === null) {
            $isErr = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE) >= 400;
        }
        if ($isErr) {
            $errBuf .= (string)$chunk;
            return $len;
        }
        if ($appErrGuard && $toChat === null && ($appErr = iflow_stream_error((string)$chunk)) !== null) {
            $streamErr = $appErr; $isErr = true; $errBuf .= (string)$chunk; return 0;
        }
        $frames = $toChat !== null ? (string)$toChat($chunk) : (string)$chunk;
        if ($streamErr !== null && $streamErr !== '') {
            return 0; // 终止接收：交由 forward_request 按失败处理
        }
        if ($frames === '') {
            return $len;
        }
        // 首帧真正要发给客户端了 → 记 TTFT（内部只在第一次生效）
        stream_ttft_mark();
        $doneSeen = false;
        stream_scan_chat($frames, $frSeen, $streamMeta, $doneSeen);
        $delta = stream_text_delta($frames);
        if ($repDetector !== null && $delta !== '' && $repDetector($delta)) {
            stream_finish($toClient, $frSeen, $streamMeta, $usageRef);
            stream_flush();
            return 0;
        }
        // chat 客户端兜底：上游以 [DONE] 收尾但漏发 finish_reason 帧时，在 [DONE] 前补合成末帧
        if ($toClient === null && !$frSeen && $doneSeen) {
            echo chat_final_chunk($streamMeta, $usageRef);
            $frSeen = true;
        }
        if ($toClient !== null) {
            $toClient($frames);
        } else {
            echo $frames;
        }
        $usageRef = capture_stream_usage($frames, $usageRef);
        stream_flush();
        return $len;
    };
}

/** 把当前缓冲推到客户端（SSE 必须逐块刷新，否则首字延迟等于整段响应时长） */
function stream_flush(): void
{
    if (ob_get_level() > 0) {
        ob_flush();
    }
    flush();
}

/**
 * 记录本次请求首字节到达时刻（TTFT 起点基准），仅第一次生效。
 * 流式的 response_ms 是整段流时长，反映不出「首字慢」；TTFT 才是体感卡顿的直接指标。
 * 存于 $GLOBALS：PHP-FPM 每请求独立进程，天然按请求隔离。
 */
function stream_ttft_mark(): void
{
    if (!isset($GLOBALS['__stream_ttft_ts'])) {
        $GLOBALS['__stream_ttft_ts'] = microtime(true);
    }
}

/** 取首字节时刻（Unix 浮点秒）；非流式或未捕获返回 null */
function stream_ttft_get(): ?float
{
    return $GLOBALS['__stream_ttft_ts'] ?? null;
}

/**
 * 清空首字节时刻。每次上游尝试（forward_request_once）开始前调用，
 * 保证换 Key / 重试后记录的是最终那次尝试的首字节，而不是更早失败尝试的。
 */
function stream_ttft_reset(): void
{
    unset($GLOBALS['__stream_ttft_ts']);
}
