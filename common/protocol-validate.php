<?php
/**
 * 模块 C：协议与工具调用结构校验（只读，绝不修改请求）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 7 章。
 *
 * 为什么需要：现有 validate_messages() 只判「是否为空」，网关对 messages 几乎原样透传。
 * 结构非法的请求（tool_calls 与 tool 结果配对断裂、tool_calls.id 重复）会让上游 400
 * 或产生语义错乱，但日志里只留下「上游 400」，无法归因到具体消息。
 *
 * 默认行为（settings.protocol_validate=0）：全部规则**只记录**
 *   → 违规项写进 request_logs.protocol_findings（逗号分隔规则名），请求照常发出。
 * 开关置 1：仅 `tool_call_orphan`（tool 结果的 tool_call_id 找不到对应 tool_calls）
 *   升级为 400 拦截——这种结构必然被上游拒或导致上下文错乱，且客户端能自己修。
 *
 * 性能（第 10 章）：一次 O(n) 遍历，纯内存，不查库。
 *
 * 关联：v1/protocol-convert.php（调用点）、common/quality-record.php（落库）、
 *       common/protocol-validate-rules.php（逐条规则实现）。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-config.php';
require_once __DIR__ . '/quality-record.php';
require_once __DIR__ . '/protocol-validate-rules.php';
// 拦截时要用 client_api_error()：公共文件自带依赖，不指望调用方已加载（见项目规约）
require_once __DIR__ . '/anthropic-error.php';

/**
 * 校验一份（已归一为 chat 形状的）请求体，把违规项写入诊断袋；必要时拦截。
 *
 * @param array      $body     协议归一后的请求体
 * @param array|null $original 归一前的原始请求体（用于「system 丢失 / 角色顺序」对比）；
 *                             null 表示本就是 chat 协议、无可对比的对象
 * @return string[] 违规规则名（去重、按发现顺序）
 */
function protocol_validate_body(array $body, ?array $original = null): array
{
    if (!quality_log_enabled() && quality_switch('protocol_validate') === '0') {
        return []; // 两个开关都关：整段校验跳过（零开销）
    }
    $msgs = $body['messages'] ?? [];
    if (!is_array($msgs)) {
        return []; // 结构异常交由上游/既有逻辑处理，本模块不重复判死
    }
    $found = [];
    // 1) 转换前后对比：system/developer 是否丢失、角色相对顺序是否被打乱
    if (is_array($original)) {
        foreach (protocol_compare_roles($original, $msgs) as $rule) {
            $found[$rule] = true;
        }
    }
    // 2) 逐条消息结构（tool_calls 结构、arguments、多模态块）
    foreach (protocol_each_message_rules($msgs) as $rule) {
        $found[$rule] = true;
    }
    // 3) tool_call_id 配对（唯一可能被升级为拦截的规则）
    if (protocol_tool_pairing_orphan($msgs)) {
        $found['tool_call_orphan'] = true;
    }
    $rules = array_keys($found);
    if ($rules !== []) {
        quality_record(['protocol_findings' => mb_substr(implode(',', $rules), 0, 191, 'UTF-8')]);
        protocol_validate_enforce($rules, $msgs);
    }
    return $rules;
}

/**
 * 按开关决定是否拦截。默认只记录；只有显式开启「记录 + 拦截」才拒绝非法配对。
 * 拦截时给出可操作的文案（指出是哪条 tool 消息对不上），而不是笼统 400。
 *
 * @param string[] $rules 已发现的违规规则名
 * @param array    $msgs  请求消息
 */
function protocol_validate_enforce(array $rules, array $msgs): void
{
    if (!in_array('tool_call_orphan', $rules, true)) {
        return;
    }
    if (!quality_flag('protocol_validate')) {
        return; // 默认 0：只记录不拦（见设计第 7.2 节）
    }
    $detail = protocol_tool_orphan_detail($msgs);
    client_api_error(
        '工具调用结构非法：' . $detail . '。请检查后重发（assistant 的 tool_calls.id 必须与后续 tool 消息的 tool_call_id 一一对应）',
        400,
        'invalid_tool_call_structure'
    );
}