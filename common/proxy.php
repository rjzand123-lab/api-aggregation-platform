<?php
/**
 * 代理：把请求转发到上游 API 源
 * 支持：非流式、流式(SSE)、单次故障切换
 */
declare(strict_types=1);

require_once __DIR__ . '/router.php';
require_once __DIR__ . '/proxy-config.php';
require_once __DIR__ . '/proxy-mihomo.php';
require_once __DIR__ . '/proxy-logger.php';
require_once __DIR__ . '/proxy-request.php';
require_once __DIR__ . '/proxy-retry.php';
require_once __DIR__ . '/proxy-failover.php';

/** 单 Key 连续失败上限：超过此值自动跳过该 Key（换下一个）；0=不限制 */
define('SOURCE_KEY_MAX_FAIL', 3);

/** 走代理请求因节点问题（连接失败/超时）时，自动切换 mihomo 节点的最大次数 */
define('PROXY_NODE_MAX_SWITCH', 3);

/** 上游 429 限流重试：首轮遇 429 的快速重试间隔（秒，2s，尽量不让用户感知到停顿）。
 *  首次请求/新对话第一轮就撞上随机密钥 429 时，不应让用户白等长间隔——先快速重打一轮，
 *  大概率命中已恢复的密钥；持续 429 才进入 SOURCE_KEY_RETRY_PROBE_WAIT 探测节奏。 */
define('SOURCE_KEY_RETRY_FIRST_WAIT', 2);
/** 上游 429 限流重试：持续 429 时的探测间隔（秒，4s；上游返回 Retry-After 头时优先用其值；0=立即重试）
 *  首轮用 FIRST_WAIT 快速重试，之后每本值（10s）探测一次，优先接上先恢复的 key，
 *  整体收敛快于长等待；长期任务不会被过密重试无限拖慢（总预算仍受 RETRY_MAX 约束） */
define('SOURCE_KEY_RETRY_PROBE_WAIT', 4);
/** 上游 429 限流重试：允许挂起的总时长上限（秒）。超过此值仍 429 则放弃、返回 429。
 *  2026-11-13 由 90 收紧到 55：必须小于外层 V1_WAIT_MAX_TOTAL(60)，否则单次请求
 *  仍会挂满 90 秒——用户体感是「卡死」，且期间占用同一密钥的并发槽位，
 *  导致他紧接着发的下一个请求被并发上限拒绝（表现为「另一个对话也不回了」）。
 *  55 秒足够覆盖一个完整的分钟限流窗口；再多等也不会更快恢复。
 *  需同时考虑 nginx fastcgi_read_timeout 与客户端超时。 */
define('SOURCE_KEY_RETRY_MAX', 55);

/**
 * 递归修复 PHP json_decode($body, true) 导致的 {} → [] 丢失问题。
 * PHP 的 assoc 模式会把空 JSON 对象 {} 解码为空 PHP 数组 []，
 * 但 {} 和 [] 在 JSON Schema 中含义不同（object vs array）。
 * 修复规则：在 JSON Schema 中，只有明确是数组的字段（required/enum/allOf/anyOf/oneOf/prefixItems）
 * 才保留空数组，其他位置的空数组均视为空对象。
 * @param array $schema 参数 schema（已由 assoc 模式解码）
 * @return array 修复后的 schema（空数组在合适位置转为 stdClass 空对象）
 */
function fix_schema_types(mixed $schema): mixed
{
    // 顶层就是空数组：原 JSON 是 `{}`（空 schema=接受任意值），必须还原成对象。
    // 少了这一条，「parameters: {}」经 json_decode 变 []、再 json_encode 又变回 []，
    // 严格校验 JSON Schema 的上游（如 AMD）会直接 400：
    //   Tool NN function has invalid 'parameters' schema: [] is not of type 'object'
    if ($schema === []) {
        return (object)[];
    }
    if (!is_array($schema)) {
        return $schema;
    }
    $arrayKeys = ['required', 'enum', 'allOf', 'anyOf', 'oneOf', 'prefixItems'];
    foreach ($schema as $k => $v) {
        if ($v === [] && !in_array($k, $arrayKeys, true)) {
            // 空数组且不是明确数组字段 → 原本是空对象 {}
            $schema[$k] = (object)[];
        } elseif (is_array($v)) {
            if (array_is_list($v)) {
                // 列表：可能是 allOf 等数组字段，或 items 数组（tuple 形式）
                foreach ($v as $i => $vv) {
                    if (is_array($vv)) {
                        $schema[$k][$i] = fix_schema_types($vv);
                    }
                }
            } else {
                // 关联数组：递归修复子对象
                $schema[$k] = fix_schema_types($v);
            }
        }
    }
    return $schema;
}

/**
 * 规整单个 tool 的 function.parameters。
 *
 * 两个必须修的场景（都是 PHP 把 JSON 的 `{}` 解成 `[]` 造成的）：
 *   1. 客户端发 `"parameters": {}` → 解成 `[]` → 原样回编码变 `[]`，严格校验的上游报
 *      「Tool NN function has invalid 'parameters' schema: [] is not of type 'object'」；
 *   2. 客户端压根没给 parameters → 上游同样拒（缺 schema）。
 * 两者都归一为空 schema 对象 `{}`（JSON Schema 里等价于"接受任意参数"），
 * 非空的 schema 递归走 fix_schema_types 修 properties 等空对象。
 *
 * @param mixed $p 原始 parameters（数组/空数组/缺失）
 * @return mixed 可直接 json_encode 的 schema（对象或数组）
 */
function tool_parameters_fix(mixed $p): mixed
{
    // 少数客户端把 schema 序列化成字符串传过来：能解就解，避免把参数定义整段丢掉
    if (is_string($p)) {
        $decoded = json_decode(trim($p), true);
        $p = is_array($decoded) ? $decoded : null;
    }
    if (!is_array($p) || $p === []) {
        return (object)[];
    }
    return fix_schema_types($p);
}

/**
 * 将 tools 字段归一化为 OpenAI 标准函数调用数组格式。
 * ZCode 等客户端会发送非标准字典格式 {name: {description, inputSchema, ...}}，
 * 或部分上游直接发送平铺格式 {type:"function", name:"...", parameters:{...}}。
 * 部分上游（Go 实现，如 agnes-ai）要求标准数组 [{type:function, function:{name,description,parameters}}]。
 * 参数 schema 位于 inputSchema.jsonSchema 而非 parameters。
 * @param mixed $tools 原始 tools 字段（null/字典/数组）
 * @return array|null 标准格式数组；无 tools 时返回 null（调用方应 unset 此字段）
 */
function normalize_tools(mixed $tools): ?array
{
    if ($tools === null || $tools === []) {
        return null;
    }
    // 已是标准数组格式（[{type:function, function:{...}}, ...]）：修复每个 tool 的 parameters
    if (array_is_list($tools)) {
        return normalize_tools_list($tools);
    }
    // 字典格式：{name: {description, inputSchema, needsApproval}} → 标准数组
    return normalize_tools_dict($tools);
}

/**
 * 归一化数组格式 tools：逐项修复/重组为标准 function 数组
 * @param array $tools 列表格式 tools（标准嵌套或平铺）
 * @return array|null 标准格式数组；全部无效时返回 null
 */
function normalize_tools_list(array $tools): ?array
{
    $normalized = [];
    foreach ($tools as $i => $t) {
        if (!is_array($t)) continue;
        // 检测是否为标准格式：已有 function 嵌套对象
        if (isset($t['function']) && is_array($t['function'])) {
            $fn = $t['function'];
            // 无论有没有传、是不是空对象，都归一成合法 schema（见 tool_parameters_fix）
            $fn['parameters'] = tool_parameters_fix($fn['parameters'] ?? null);
            $normalized[] = ['type' => 'function', 'function' => $fn];
        } elseif (isset($t['name']) && isset($t['parameters'])) {
            // 平铺格式：{type:"function", name:"...", parameters:{...}}
            $params = tool_parameters_fix($t['parameters'] ?? null);
            $normalized[] = [
                'type' => 'function',
                'function' => [
                    'name' => (string)$t['name'],
                    'description' => (string)($t['description'] ?? ''),
                    'parameters' => $params,
                ],
            ];
        }
        // 其他未知格式，跳过
    }
    return $normalized ?: null;
}

/**
 * 归一化字典格式 tools：{name: {description, inputSchema, needsApproval}} → 标准数组
 * 参数 schema 取 inputSchema.jsonSchema，缺失时回退为开放 object
 * @param array $tools 字典格式 tools（name → 定义）
 * @return array|null 标准格式数组；全部无效时返回 null
 */
function normalize_tools_dict(array $tools): ?array
{
    $out = [];
    foreach ($tools as $name => $def) {
        if (!is_array($def) || !is_string($name)) {
            continue;
        }
        // 提取参数 schema：inputSchema.jsonSchema → parameters
        $params = $def['inputSchema']['jsonSchema'] ?? null;
        if ($params === null || !is_array($params) || !isset($params['type'])) {
            $params = ['type' => 'object', 'properties' => (object)[]];
        } else {
            $params = tool_parameters_fix($params);
        }
        $out[] = [
            'type' => 'function',
            'function' => [
                'name' => $name,
                'description' => (string)($def['description'] ?? ''),
                'parameters' => $params,
            ],
        ];
    }
    return $out ?: null;
}
