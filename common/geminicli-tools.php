<?php
/**
 * Gemini 工具声明与 JSON Schema 清洗（protocol=gemini-cli 专用）
 *
 * Gemini 的 functionDeclarations 对 JSON Schema 只认 7 个关键字、type 必须大写、
 * enum 只能是字符串（参考实现 justlovemaki/AIClient2API 的 GEMINI_ALLOWED_KEYS
 * 与 cleanJsonSchemaProperties）。直接透传 OpenAI 的 schema 会被上游 400，
 * 故统一过一遍白名单。声明字段名用 parametersJsonSchema（与参考实现一致）。
 *
 * 无工具时必须整段不发：上游对空 functionDeclarations 会报 Improperly formed request。
 *
 * 关联：common/geminicli-messages.php（messages → contents）、common/geminicli-upstream.php
 */
declare(strict_types=1);

/** Gemini 只认这 7 个 schema 关键字（参考实现 GEMINI_ALLOWED_KEYS） */
function geminicli_schema_allowed(): array
{
    return ['type', 'description', 'properties', 'required', 'enum', 'items', 'nullable'];
}

/** 清洗 JSON Schema：白名单过滤 + type 大写 + enum 只留字符串 + 数组 type 里的 null */
function geminicli_clean_schema(mixed $schema): mixed
{
    if (!is_array($schema)) {
        return $schema;
    }
    if (array_is_list($schema)) {
        return array_map('geminicli_clean_schema', $schema);
    }
    $out = [];
    foreach ($schema as $k => $v) {
        if (!in_array((string)$k, geminicli_schema_allowed(), true)) {
            continue;
        }
        if ($k === 'properties' && is_array($v)) {
            $props = [];
            foreach ($v as $pk => $pv) {
                $props[(string)$pk] = geminicli_clean_schema($pv);
            }
            $out['properties'] = $props !== [] ? $props : new stdClass();
            continue;
        }
        if ($k === 'items') {
            $out['items'] = geminicli_clean_schema($v);
            continue;
        }
        if ($k === 'enum' && is_array($v)) {
            $strs = array_values(array_filter($v, 'is_string'));
            if (count($strs) > 0) {
                $out['enum'] = $strs;
            }
            continue;
        }
        if ($k === 'type') {
            $types = is_array($v) ? $v : [$v];
            if (in_array('null', $types, true)) {
                $out['nullable'] = true;
            }
            foreach ($types as $t) {
                if (is_string($t) && $t !== '' && $t !== 'null') {
                    $out['type'] = strtoupper($t);
                    break;
                }
            }
            continue;
        }
        $out[$k] = $v;
    }
    return $out;
}

/** OpenAI tools → Gemini functionDeclarations；无工具返回 null（空数组上游会报错） */
function geminicli_tool_declarations(mixed $tools): ?array
{
    if (!is_array($tools) || count($tools) === 0) {
        return null;
    }
    $decls = [];
    foreach ($tools as $t) {
        if (!is_array($t)) {
            continue;
        }
        $fn = is_array($t['function'] ?? null) ? $t['function'] : (isset($t['name']) ? $t : null);
        if ($fn === null) {
            continue;
        }
        $name = trim((string)($fn['name'] ?? ''));
        if ($name === '') {
            continue;
        }
        $params = $fn['parameters'] ?? $fn['input_schema'] ?? null;
        $decls[] = [
            'name'                 => $name,
            'description'          => mb_substr((string)($fn['description'] ?? ''), 0, 1024),
            'parametersJsonSchema' => is_array($params)
                ? geminicli_clean_schema($params)
                : ['type' => 'OBJECT', 'properties' => new stdClass()],
        ];
    }
    return count($decls) > 0 ? [['functionDeclarations' => $decls]] : null;
}
