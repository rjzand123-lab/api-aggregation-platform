<?php
/**
 * Anthropic ⇄ chat 的 tools / tool_choice 形状转换
 * 依赖 normalize_tools()（common/proxy.php）修补 JSON Schema 的空对象/空数组；
 * 该 require 在 proxy.php 自身的加载链中会被跳过（require_once），不影响函数声明顺序。
 */
declare(strict_types=1);

require_once __DIR__ . '/proxy.php';

/**
 * Anthropic tools [{name,description,input_schema}] → chat 标准 function 数组。
 * input_schema 缺失时补成合法的空对象 schema：Anthropic/部分上游对空 schema 直接回 400
 * （客户端表现为 "invalid arguments"）。
 */
function anthropic_tools_to_chat(mixed $tools): ?array
{
    if (!is_array($tools) || !$tools) {
        return null;
    }
    $built = [];
    foreach ($tools as $t) {
        if (!is_array($t)) {
            continue;
        }
        $schema = is_array($t['input_schema'] ?? null) ? $t['input_schema'] : null;
        if ($schema === null || !isset($schema['type'])) {
            $schema = ['type' => 'object', 'properties' => new stdClass()];
        }
        $built[] = [
            'type'     => 'function',
            'function' => [
                'name'        => (string)($t['name'] ?? ''),
                'description' => (string)($t['description'] ?? ''),
                'parameters'  => $schema,
            ],
        ];
    }
    return $built ? normalize_tools($built) : null;
}

/** Anthropic tool_choice → chat tool_choice；无法识别时返回 null（不带该字段） */
function anthropic_tool_choice_to_chat(mixed $tc): mixed
{
    if (is_string($tc)) {
        return $tc === 'none' ? 'none' : ($tc === 'any' ? 'required' : 'auto');
    }
    if (!is_array($tc)) {
        return null;
    }
    return match ((string)($tc['type'] ?? '')) {
        'auto', 'none' => (string)$tc['type'],
        'any'          => 'required',
        'tool'         => ['type' => 'function', 'function' => ['name' => (string)($tc['name'] ?? '')]],
        default        => null,
    };
}
