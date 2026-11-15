<?php
/**
 * Trae 请求上下文裁剪（按字符预算）。
 *
 * 背景：Trae 反代单次请求体有窗口上限——实测约 2.3 万字符可通过、2.5 万字符起
 * 上游返回 4026「context length has exceeded the maximum limit」。agent 一调工具，
 * 多个工具结果全量回传就把请求撑到 4~5 万字符，整条必然失败（见 2026-11-10 排障记录）。
 *
 * 策略（budget <= 0 时完全不动）：
 *   1. system 消息永远保留；
 *   2. 单条超长内容先截断，避免一条消息吃掉整个预算；
 *   3. 其余消息按「轮」分组：assistant(tool_calls) 与其后的 tool 归为一轮，
 *      从最新往旧累加，超出预算的早期轮整体丢弃（保证 tool_calls 与 tool 不悬空）；
 *   4. 最后一轮无论如何保留（否则请求失去意义）。
 *
 * 关联：common/trae-upstream.php（trae_build_request 调用）、
 *       common/context-trim-note.php（裁剪摘要登记，供 MSG-DIAG 读取）、
 *       api_sources.context_budget_chars（后台可调的预算，0=不裁剪）。
 */
declare(strict_types=1);

require_once __DIR__ . '/context-trim-note.php';

/** 单条消息占用的字符数（content + tool_calls 参数），用于预算累加。 */
function trae_msg_chars(array $m): int
{
    $n = 0;
    $c = $m['content'] ?? null;
    if (is_string($c)) {
        $n += mb_strlen($c);
    } elseif (is_array($c)) {
        $n += mb_strlen((string)json_encode($c, JSON_UNESCAPED_UNICODE));
    }
    if (!empty($m['tool_calls']) && is_array($m['tool_calls'])) {
        $n += mb_strlen((string)json_encode($m['tool_calls'], JSON_UNESCAPED_UNICODE));
    }
    return $n;
}

/** 把单条消息的 content 截断到 $cap 字符，超出部分用标记代替（tool_calls 不动）。 */
function trae_msg_truncate(array $m, int $cap): array
{
    $c = $m['content'] ?? null;
    if (is_string($c) && $cap > 0) {
        $len = mb_strlen($c);
        if ($len > $cap) {
            $m['content'] = mb_substr($c, 0, $cap) . "\n…[已截断 " . ($len - $cap) . ' 字符]';
        }
    }
    return $m;
}

/**
 * 按字符预算裁剪消息数组。
 *
 * 实现要点：先截断单条超长消息，再把消息分成「轮」（assistant.tool_calls 与其后
 * 连续的 tool 结果为一轮），从最新一轮往旧累加预算，装不下的早期轮整轮丢弃；
 * 最后按**原始顺序**输出保留的消息，system 消息永远保留。
 *
 * @param array  $messages OpenAI chat messages
 * @param int    $budget   字符预算；<=0 表示不裁剪
 * @param string $notePrefix 裁剪摘要的主体名（默认「trae 上下文」；通用上下文预算传
 *                          「通用上下文」，避免非 Trae 渠道的日志里出现「trae 上下文裁剪」误导排查）
 * @return array 裁剪后的消息数组（顺序与原数组一致）
 */
function trae_trim_messages(array $messages, int $budget, string $notePrefix = 'trae 上下文'): array
{
    if ($budget <= 0 || $messages === []) {
        return $messages;
    }
    // 1) 单条超长先截断：上限取预算的 1/3，至少 1000，避免一条消息独吞预算
    $cap = max(1000, intdiv($budget, 3));
    $msgs = [];
    foreach ($messages as $m) {
        $msgs[] = is_array($m) ? trae_msg_truncate($m, $cap) : $m;
    }
    $n = count($msgs);
    $chars = [];
    $roles = [];
    foreach ($msgs as $i => $m) {
        $chars[$i] = is_array($m) ? trae_msg_chars($m) : 0;
        $roles[$i] = is_array($m) ? (string)($m['role'] ?? '') : '';
    }
    // 2) 分组：assistant(tool_calls) + 其后连续的 tool 结果 = 一轮，其余每条自成一轮
    $groups = [];
    $i = 0;
    while ($i < $n) {
        if ($roles[$i] === 'assistant' && is_array($msgs[$i]) && !empty($msgs[$i]['tool_calls'])) {
            $g = [$i];
            $j = $i + 1;
            while ($j < $n && $roles[$j] === 'tool') {
                $g[] = $j;
                $j++;
            }
            $groups[] = $g;
            $i = $j;
        } else {
            $groups[] = [$i];
            $i++;
        }
    }
    // 3) system 消息无条件保留，先计入已用预算
    $keep = array_fill(0, $n, false);
    $used = 0;
    foreach ($msgs as $idx => $m) {
        if ($roles[$idx] === 'system') {
            $keep[$idx] = true;
            $used += $chars[$idx];
        }
    }
    // 4) 从最新一轮往旧累加，装不下即停止（更早的整轮丢弃）；最后一轮无论如何保留
    $last = count($groups) - 1;
    for ($k = $last; $k >= 0; $k--) {
        $g = $groups[$k];
        $sum = 0;
        $isSystem = false;
        foreach ($g as $idx) {
            $sum += $chars[$idx];
            if ($roles[$idx] === 'system') {
                $isSystem = true;
            }
        }
        if ($isSystem) {
            continue; // 已在第 3 步保留
        }
        if ($k === $last || $used + $sum <= $budget) {
            foreach ($g as $idx) {
                $keep[$idx] = true;
            }
            $used += $sum;
            continue;
        }
        break;
    }
    // 5) 兜底：若保留下来仍超预算（典型是「最后一轮」本身很大，被强制保留），
    //    按剩余预算对非 system 消息均分再截断一次，保证总量一定落在预算内。
    //    system 不参与均分（它是行为指令，截断会改变模型表现）。
    $sysUsed = 0;
    $nonSysKept = 0;
    $keptUsed = 0;
    foreach ($msgs as $idx => $m) {
        if (!$keep[$idx]) {
            continue;
        }
        $keptUsed += $chars[$idx];
        if ($roles[$idx] === 'system') {
            $sysUsed += $chars[$idx];
        } else {
            $nonSysKept++;
        }
    }
    if ($keptUsed > $budget && $nonSysKept > 0) {
        $cap2 = max(300, intdiv(max(0, $budget - $sysUsed), $nonSysKept));
        $keptUsed = $sysUsed;
        foreach ($msgs as $idx => $m) {
            if ($keep[$idx] && $roles[$idx] !== 'system') {
                $msgs[$idx] = trae_msg_truncate($m, $cap2);
                $keptUsed += trae_msg_chars($msgs[$idx]);
            }
        }
    }
    $used = $keptUsed;
    // 6) 按原始顺序输出保留的消息
    $out = [];
    foreach ($msgs as $idx => $m) {
        if ($keep[$idx]) {
            $out[] = $m;
        }
    }
    if (count($out) !== count($messages)) {
        $note = sprintf(
            '%s裁剪：%d → %d 条消息（预算 %d 字符，实际约 %d）',
            $notePrefix, count($messages), count($out), $budget, $used
        );
        context_trim_note($note);
        error_log($note);
    }
    return $out;
}
