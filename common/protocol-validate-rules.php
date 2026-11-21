<?php
/**
 * 模块 C 的逐条结构规则（纯函数，便于单测）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 7.2 节校验项表。
 * 规则名统一用下划线短语，直接作为 request_logs.protocol_findings 的取值，
 * 便于后续按规则名做统计（「哪条规则最常触发」）。
 *
 * 原则：只判断「是否违规」，不修改任何消息；所有遍历为 O(n)，不含 DB/网络操作。
 *
 * 关联：common/protocol-validate.php（编排与拦截决策）。
 */
declare(strict_types=1);

/** 角色序列（developer 视同 system 参与对比，见 7.2「忽略 developer→system」） */
function protocol_role_seq(array $msgs): array
{
    $out = [];
    foreach ($msgs as $m) {
        if (!is_array($m)) {
            continue;
        }
        $role = (string)($m['role'] ?? '');
        $out[] = $role === 'developer' ? 'system' : $role;
    }
    return $out;
}

/**
 * 转换前后对比：system/developer 丢失 + 角色相对顺序。
 * @return string[] 规则名列表
 */
function protocol_compare_roles(array $original, array $after): array
{
    $rules = [];
    $before = protocol_role_seq(is_array($original['messages'] ?? null) ? $original['messages'] : []);
    $now = protocol_role_seq($after);
    // system 丢失：转换前有、转换后一条不剩（会直接改变模型行为，属可记录的高危项）
    if (in_array('system', $before, true) && !in_array('system', $now, true)) {
        $rules[] = 'system_lost';
    }
    // 角色相对顺序：过滤出非 system 角色后比较先后关系是否被调换
    $seqBefore = array_values(array_filter($before, static fn($r) => $r !== 'system'));
    $seqNow = array_values(array_filter($now, static fn($r) => $r !== 'system'));
    if ($seqBefore !== $seqNow && $seqBefore !== [] && $seqNow !== []) {
        $rules[] = 'role_reordered';
    }
    return $rules;
}

/**
 * 逐条消息结构规则：assistant 结构、tool_calls.id、arguments、多模态块。
 * @return string[] 规则名列表
 */
function protocol_each_message_rules(array $msgs): array
{
    $rules = [];
    $seenIds = [];
    foreach ($msgs as $m) {
        if (!is_array($m)) {
            continue;
        }
        $role = (string)($m['role'] ?? '');
        $tc = $m['tool_calls'] ?? null;
        $content = $m['content'] ?? null;
        // assistant 结构：带 tool_calls 时 content 可为 null；不带时应有内容
        if ($role === 'assistant' && (!is_array($tc) || $tc === []) && ($content === null || $content === '')) {
            $rules['assistant_empty'] = true;
        }
        if (is_array($tc)) {
            $rules += protocol_tool_calls_rules($tc, $seenIds);
        }
        // 多模态内容块：只识别已知块类型，未知块记录（能力是否支持由模块 D/模型能力表判断）
        if (is_array($content)) {
            foreach ($content as $part) {
                $type = is_array($part) ? (string)($part['type'] ?? '') : '';
                if (!in_array($type, ['text', 'image_url', 'input_image', 'image', 'audio', 'input_audio', 'file'], true)) {
                    $rules['media_block_unknown'] = true;
                }
            }
        }
    }
    return array_keys($rules);
}

/**
 * 单个 assistant 的 tool_calls 规则：id 非空且唯一、arguments 是合法 JSON 且非空。
 * @param array $tc      该消息的 tool_calls
 * @param array $seenIds 跨消息累计的 id 集合（引用传递，检测全局重复）
 * @return array<string,bool> 规则名 => true
 */
function protocol_tool_calls_rules(array $tc, array &$seenIds): array
{
    $rules = [];
    foreach ($tc as $call) {
        if (!is_array($call)) {
            $rules['tool_call_id_missing'] = true;
            continue;
        }
        $id = trim((string)($call['id'] ?? ''));
        if ($id === '') {
            $rules['tool_call_id_missing'] = true;
        } elseif (isset($seenIds[$id])) {
            $rules['tool_call_id_dup'] = true;
        } else {
            $seenIds[$id] = true;
        }
        $args = $call['function']['arguments'] ?? null;
        if ($args === null || $args === '') {
            $rules['tool_args_empty'] = true;
        } elseif (is_string($args)) {
            // arguments 必须是合法 JSON 字符串（上游普遍按字符串解析后再校验 schema）
            $decoded = json_decode($args, true);
            if (!is_array($decoded)) {
                $rules['tool_args_invalid'] = true;
            }
        }
    }
    return $rules;
}

/**
 * tool_call_id 是否可匹配：每条 role=tool 的 tool_call_id 必须出现在此前某条
 * assistant 的 tool_calls 中。这是唯一可能升级为「拦截」的规则（见设计 7.2）。
 */
function protocol_tool_pairing_orphan(array $msgs): bool
{
    $declared = [];
    foreach ($msgs as $m) {
        if (!is_array($m)) {
            continue;
        }
        $role = (string)($m['role'] ?? '');
        if ($role === 'assistant' && is_array($m['tool_calls'] ?? null)) {
            foreach ($m['tool_calls'] as $call) {
                if (is_array($call)) {
                    $id = trim((string)($call['id'] ?? ''));
                    if ($id !== '') {
                        $declared[$id] = true;
                    }
                }
            }
            continue;
        }
        if ($role !== 'tool') {
            continue;
        }
        $tid = trim((string)($m['tool_call_id'] ?? ''));
        if ($tid === '' || !isset($declared[$tid])) {
            return true;
        }
    }
    return false;
}

/** 指出第一条对不上的 tool 消息，供拦截文案定位（不给完整内容，避免回显用户数据） */
function protocol_tool_orphan_detail(array $msgs): string
{
    $declared = [];
    foreach ($msgs as $i => $m) {
        if (!is_array($m)) {
            continue;
        }
        $role = (string)($m['role'] ?? '');
        if ($role === 'assistant' && is_array($m['tool_calls'] ?? null)) {
            foreach ($m['tool_calls'] as $call) {
                if (is_array($call)) {
                    $id = trim((string)($call['id'] ?? ''));
                    if ($id !== '') {
                        $declared[$id] = true;
                    }
                }
            }
            continue;
        }
        if ($role !== 'tool') {
            continue;
        }
        $tid = trim((string)($m['tool_call_id'] ?? ''));
        if ($tid === '') {
            return '第 ' . ($i + 1) . ' 条 tool 消息缺少 tool_call_id';
        }
        if (!isset($declared[$tid])) {
            return '第 ' . ($i + 1) . ' 条 tool 消息的 tool_call_id 在其之前没有对应的 tool_calls';
        }
    }
    return '工具调用配对不完整';
}