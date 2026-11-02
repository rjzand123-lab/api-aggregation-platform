<?php
/**
 * 流式输出复读机（degenerate repetition）检测与截断。
 *
 * 背景：某些模型（尤其小模型/快速模型）在特定提示词下会陷入输出死循环，
 * 不断重复同一短句（如"你好你好你好……"），直到 max_tokens 耗尽或超时，
 * 表现为"无限重复回答"。网关是透传，无法阻止模型生成，但可以在流式转发时
 * 实时检测重复并截断，让客户端正常结束，避免无限消耗上游额度与带宽。
 *
 * 检测原理：维护最近一段输出文本的滚动窗口，检测窗口末尾是否由某个短句
 * 连续重复构成。一旦连续重复次数达到阈值，判定为复读机。
 */
declare(strict_types=1);

/** 复读检测：滚动窗口保留的最大字符数（只检测最近这段输出） */
define('REPETITION_WINDOW', 400);
/** 复读检测：候选重复单元的最小长度（字符） */
define('REPETITION_UNIT_MIN', 2);
/** 复读检测：候选重复单元的最大长度（字符） */
define('REPETITION_UNIT_MAX', 40);
/** 复读检测：同一短句连续重复达到该次数即判定复读并截断 */
define('REPETITION_TRIGGER', 6);

/**
 * 复读检测器（闭包工厂）。返回一个回调，每次收到流式文本增量时调用。
 * 内部维护滚动窗口，检测到复读后置位 $stopped 并返回 true。
 *
 * @param bool $stopped 引用：检测到复读后置 true，调用方据此停止转发
 * @return callable(string):bool 返回 true 表示本次增量触发了复读截断
 */
function repetition_detector(bool &$stopped): callable
{
    $buf = '';
    return function (string $text) use (&$buf, &$stopped): bool {
        if ($stopped) {
            return true;
        }
        if ($text === '') {
            return false;
        }
        $buf .= $text;
        // 只保留窗口内字符，避免无限增长
        if (mb_strlen($buf, 'UTF-8') > REPETITION_WINDOW) {
            $buf = mb_substr($buf, -REPETITION_WINDOW, null, 'UTF-8');
        }
        if (detect_repetition($buf)) {
            $stopped = true;
            return true;
        }
        return false;
    };
}

/**
 * 从上游 chat SSE chunk 中提取文本增量（choices[0].delta.content）。
 * 上游始终返回 chat SSE 格式（responses 协议也是先转 chat 再转发）。
 * 用于复读检测：只关心模型吐出的正文文本，忽略 reasoning_content 等。
 * @return string 提取到的文本增量；无正文或非文本 chunk 返回 ''
 */
function stream_text_delta(string $chunk): string
{
    $out = '';
    foreach (explode("\n", $chunk) as $line) {
        if (strncmp($line, 'data:', 5) !== 0) {
            continue;
        }
        $data = trim(substr($line, 5));
        if ($data === '' || $data === '[DONE]') {
            continue;
        }
        $j = json_decode($data, true);
        if (!is_array($j)) {
            continue;
        }
        $delta = $j['choices'][0]['delta'] ?? null;
        if (!is_array($delta)) {
            continue;
        }
        $c = $delta['content'] ?? null;
        if (is_string($c) && $c !== '') {
            $out .= $c;
        }
    }
    return $out;
}

/**
 * 检测窗口末尾是否由某个短句连续重复构成。
 * 对每个候选单元长度 L，取末尾 L 字符作为单元，向前数连续重复次数，
 * 达到 REPETITION_TRIGGER 即判定复读。
 */
function detect_repetition(string $window): bool
{
    $len = mb_strlen($window, 'UTF-8');
    if ($len < REPETITION_UNIT_MIN * REPETITION_TRIGGER) {
        return false;
    }
    for ($L = REPETITION_UNIT_MIN; $L <= REPETITION_UNIT_MAX; $L++) {
        if ($L * REPETITION_TRIGGER > $len) {
            break;
        }
        $unit = mb_substr($window, -$L, null, 'UTF-8');
        // 从末尾向前数连续重复次数
        $count = 1;
        $pos = $len - $L;
        while ($pos >= $L) {
            $prev = mb_substr($window, $pos - $L, $L, 'UTF-8');
            if ($prev !== $unit) {
                break;
            }
            $count++;
            $pos -= $L;
        }
        if ($count >= REPETITION_TRIGGER) {
            return true;
        }
    }
    return false;
}
