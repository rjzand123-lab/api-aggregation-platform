<?php
/**
 * 思考档位声明的归一化（model_meta.effort_json 的写入校验）。
 *
 * 从 common/model-meta.php 拆出（原文件超 200 行硬上限）。
 * 存档结构只保留三个键：options（合并档位）/ by_function（按槽位声明）/ default。
 * 数据来源：IDE 快照导入（Trae state.vscdb、models.json）或人工填写。
 *
 * 关联：common/model-meta.php（model_meta_save 调用）、common/trae-effort.php（读取解析）。
 */
declare(strict_types=1);

/**
 * 思考档位声明归一：显式传数组/合法 JSON → 规范化后的 JSON 字符串；传空串 → 清空；
 * 传 null（未提供）→ 保留既有值；非法 JSON → 保留既有值（不因一次脏提交丢配置）。
 * 结构只保留 options / by_function / default 三个键，避免把任意大对象写进库。
 */
function model_meta_effort_json(mixed $in, string $prev): string
{
    if ($in === null) {
        return $prev;
    }
    if (is_string($in)) {
        $in = trim($in);
        if ($in === '') {
            return '';
        }
        $decoded = json_decode($in, true);
        if (!is_array($decoded)) {
            return $prev;
        }
        $in = $decoded;
    }
    if (!is_array($in)) {
        return $prev;
    }
    $norm = [];
    if (is_array($in['options'] ?? null)) {
        $norm['options'] = array_values(array_filter(array_map('strval', $in['options']), static fn($s) => $s !== ''));
    }
    if (is_array($in['by_function'] ?? null)) {
        $byFn = [];
        foreach ($in['by_function'] as $fn => $cfg) {
            if (!is_array($cfg)) {
                continue;
            }
            $byFn[(string)$fn] = [
                'support_thinking' => ($cfg['support_thinking'] ?? false) === true,
                'options' => is_array($cfg['options'] ?? null)
                    ? array_values(array_filter(array_map('strval', $cfg['options']), static fn($s) => $s !== ''))
                    : [],
                'default_level' => is_string($cfg['default_level'] ?? null) ? $cfg['default_level'] : null,
            ];
        }
        if ($byFn !== []) {
            $norm['by_function'] = $byFn;
        }
    }
    if (is_string($in['default'] ?? null) && $in['default'] !== '') {
        $norm['default'] = $in['default'];
    }
    if ($norm === []) {
        return '';
    }
    $json = (string)json_encode($norm, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    // 防御：单模型档位声明不该超过 8KB，超了视为异常输入不落库
    return strlen($json) > 8192 ? $prev : $json;
}

/**
 * 从声明 JSON 取出合并后的「原生档位」列表（供后台/用户端展示用）。
 * 与 /v1/models 输出的客户端档位不同，这里保持上游原始写法（light/high/extra_high），
 * 因为它是「该模型支持哪些档位」的权威表述。
 *
 * @return string[] 空数组表示未声明或不支持思考
 */
function model_meta_effort_options(string $effortJson): array
{
    if ($effortJson === '') {
        return [];
    }
    $d = json_decode($effortJson, true);
    if (!is_array($d)) {
        return [];
    }
    $out = [];
    foreach ((array)($d['by_function'] ?? []) as $cfg) {
        if (is_array($cfg) && ($cfg['support_thinking'] ?? false) === true) {
            foreach ((array)($cfg['options'] ?? []) as $o) {
                $s = trim((string)$o);
                if ($s !== '') {
                    $out[$s] = true;
                }
            }
        }
    }
    foreach ((array)($d['options'] ?? []) as $o) {
        $s = trim((string)$o);
        if ($s !== '') {
            $out[$s] = true;
        }
    }
    return array_keys($out);
}
