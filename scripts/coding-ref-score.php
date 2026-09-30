<?php
/**
 * 编程参考分打分策略（供 scripts/fetch-coding-ref.php 使用）
 *
 * 依据来源（按优先级）：
 *   1. Artificial Analysis 编程指数（coding_index，0-100 实测基准）——首选，真实反映代码能力
 *   2. DesignArena 代码类 ELO（codecategories）——折算到 0-100
 *   3. 厂商官方自述词义（定位语义驱动）——兜底（无实测数据的模型）
 *
 * 原则：只采用公开权威数据折算，不猜测、不编造；
 * 参考分 ≥ 阈值（settings.coding_ref_threshold，默认 65）自动勾「编程」。
 */
declare(strict_types=1);

/** 编程信号 → 参考分（0-100，定位语义驱动，非关键词计数）
 * 三级判定，避免"营销文案里多写了几个 coding 词就得高分"的虚假精度：
 *   - 强定位：官方明确编程定位短语（for coding / coding + 基准提及等）→ 85-90
 *   - 中定位：编程是官方明示能力之一（coding/agentic/software engineering 组合）→ 65-75
 *   - 弱提及：仅零星出现 coding/code 等词 → 45-55（不足 65 阈值，不误勾「编程」）
 *   - 无信号 → 0 不标注
 */
function ref_score_from_description(string $desc): array
{
    $d = strtolower($desc);
    $strongPhrases = [
        'for coding', 'suited for coding', 'coding proficiency', 'optimized for coding',
        'coding workflows', 'software engineering', 'code generation',
        'swe-bench', 'swebench', 'livecodebench', 'humaneval', 'codeforces',
        'coding agent', 'agentic coding', 'code completion', 'coding assistant',
        'programming tasks', 'coding tasks', 'code repair', 'code review',
    ];
    $midTerms = ['coding', 'code', 'programming', 'developer', 'software', 'engineering', 'agentic'];

    $strongHits = 0;
    foreach ($strongPhrases as $p) {
        if (strpos($d, $p) !== false) {
            $strongHits++;
        }
    }
    $midHits = 0;
    foreach ($midTerms as $t) {
        if (strpos($d, $t) !== false) {
            $midHits++;
        }
    }

    if ($strongHits >= 2) {
        $score = 90;
        $note = '官方自述明确编程定位（多信号）';
    } elseif ($strongHits === 1) {
        $score = $midHits >= 2 ? 85 : 70;
        $note = '官方自述明确编程定位';
    } elseif ($midHits >= 3) {
        $score = 70;
        $note = '官方自述将编程列为能力之一';
    } elseif ($midHits === 2) {
        $score = 55;
        $note = '官方自述提及编程/代码能力';
    } elseif ($midHits === 1) {
        $score = 45;
        $note = '官方自述轻微提及编程';
    } else {
        return ['score' => 0, 'note' => ''];
    }
    return ['score' => $score, 'note' => $note];
}

/** DesignArena 代码类 ELO → 0-100（ELO 850-1450 线性锚定，越界截断） */
function elo_to_score(int $elo): int
{
    $s = (int)round((max(0, $elo - 850)) / 6);
    return max(0, min(100, $s));
}

/**
 * 综合打分：实测基准优先（coding_index → codecategories ELO），无实测回退官方自述。
 * @return array{score:int,note:string}
 */
function ref_score_combined(string $desc, ?int $codingIndex, ?int $codeElo): array
{
    if ($codingIndex !== null) {
        return ['score' => max(0, min(100, $codingIndex)), 'note' => 'Artificial Analysis 编程指数 ' . $codingIndex];
    }
    if ($codeElo !== null) {
        return ['score' => elo_to_score($codeElo), 'note' => 'DesignArena 代码类 ELO ' . $codeElo . ' 折算'];
    }
    return ref_score_from_description($desc);
}
