<?php
/**
 * 上下文裁剪摘要登记（跨协议通用）。
 *
 * 有窗口上限的上游（Trae 等）在发请求前会裁剪消息；裁剪结果必须能出现在
 * request_logs 的 MSG-DIAG 里，否则事后只看到「4026/上下文超限」，
 * 看不出「其实已经裁过、还是不够」。
 *
 * 约定：各协议的裁剪模块调用 context_trim_note($note) 写入，
 *      响应处理器调用 context_trim_note() 读取；同一请求内多次写入按行合并。
 *      PHP 静态变量随请求结束自动复位，不会跨请求串味。
 *
 * 关联：common/trae-trim.php（写入方）、v1/response-handler.php（读取方）。
 */
declare(strict_types=1);

/** 摘要条数上限：正常一次请求只会有 1~2 条（换密钥/换源重试），
 *  上限只是防御极端情况（多协议反复裁剪）时 MSG-DIAG 被撑长。
 *  用 defined() 守卫，避免与其他模块的同名常量冲突。 */
if (!defined('CONTEXT_TRIM_NOTE_MAX')) {
    define('CONTEXT_TRIM_NOTE_MAX', 5);
}

/**
 * 读写本请求的裁剪摘要。
 *
 * @param string|null $set 传入则追加一条摘要（与已有内容全局去重）；null（默认）读取全部
 * @return string 已登记的摘要，多行用换行连接；无裁剪时为空串
 */
function context_trim_note(?string $set = null): string
{
    static $notes = [];
    if ($set !== null && $set !== '') {
        // 全局去重：换密钥/换源会重复构建同一请求，相同摘要不应堆叠多行
        if (!in_array($set, $notes, true)) {
            $notes[] = $set;
            // 超上限时丢最旧的，保留最近的裁剪记录
            if (count($notes) > CONTEXT_TRIM_NOTE_MAX) {
                array_shift($notes);
            }
        }
    }
    return implode("\n", $notes);
}
