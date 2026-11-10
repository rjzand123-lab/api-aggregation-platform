<?php
/**
 * 「暂时没有可用源」的可等待异常。
 *
 * 背景：上游限流（429 / rpm exhausted）时，直接给客户端返回 429 会让 AI 工具把整段对话判为失败，
 * 用户往往被迫重发全部上下文，消耗大量 token。流式请求应保持连接、周期性发 SSE 注释行保活，
 * 等上游配额窗口恢复后继续这次对话。
 *
 * 用法：v1/index.php 对流式请求设置 $GLOBALS['V1_WAIT_NO_SOURCE']=true；
 * 选源失败/冷却期命中时调用 wait_no_source_throw() 抛异常，由入口捕获后等待重试。
 */
declare(strict_types=1);

/**
 * 单次建议等待上限（秒）：冷却剩余时间超过它就直接放弃等待、立刻告知客户端。
 * 限流类源级冷却已收敛到 ≤60 秒，这里留 70 秒余量，正好能等完一个分钟窗口。
 */
if (!defined('V1_WAIT_MAX_TRY')) {
    define('V1_WAIT_MAX_TRY', 70);
}

/** 单次请求累计等待上限（秒）：到点仍未拿到源就放弃，避免连接无限挂着像"服务器卡死"。 */
if (!defined('V1_WAIT_MAX_TOTAL')) {
    define('V1_WAIT_MAX_TOTAL', 180);
}

final class NoSourceException extends RuntimeException
{
    /** 建议等待秒数（来自冷却剩余时间/限流窗口） */
    public int $retryAfter;

    public function __construct(int $retryAfter, string $message = '上游限流，等待恢复')
    {
        parent::__construct($message);
        $this->retryAfter = max(1, $retryAfter);
    }
}

/** 当前请求是否处于「流式等待恢复」模式 */
function wait_no_source_enabled(): bool
{
    return !empty($GLOBALS['V1_WAIT_NO_SOURCE']);
}

/** 流式等待模式下抛出可等待异常；非等待模式什么也不做（调用方继续走原错误返回） */
function wait_no_source_throw(int $retryAfter): void
{
    if (wait_no_source_enabled()) {
        throw new NoSourceException($retryAfter);
    }
}
