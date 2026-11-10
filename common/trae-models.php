<?php
/**
 * Trae 模型目录快照解析（protocol=trae 专用）
 *
 * 为什么需要这个文件：Trae 的「IDE 里显示哪些模型」和「每个模型支持哪些思考档位」
 * 都写在桌面端 state.vscdb 的 model_list_map 里，服务端**没有**对应接口。
 * 倍率注册表（batch_get_detail_param）虽然也回一堆 config_name，但那是配置注册表
 * （实测 302 条），**不等于 IDE 显示的模型集合** —— 拿它当目录会把用户界面上
 * 根本看不到的模型也列出来，所以不能这么用。
 *
 * 唯一可靠来源是桌面端导出脚本产出的 models.json：
 *   node scripts/export-trae-plain.mjs --app cn
 *   → ~/.dsh/trae-cn/models.json
 * 它里面的 models[] 带：
 *   id / name / contextWindow / maxTokens / supportsImages / groups
 *   reasoningByGroup: { function名: reasoning_effort_config }   ← 档位声明（上游下发）
 *   其中 reasoning_effort_config = {support_thinking, options[], default_level}
 *
 * 本文件只做纯解析，不联网、不写库。
 *
 * 关联：common/trae-catalog.php（倍率匹配）、api/admin-routes/trae.php
 */
declare(strict_types=1);

/** 档位声明归一：把 reasoning_effort_config 收敛成可展示结构 */
function trae_effort_config(array $cfg): array
{
    $options = [];
    foreach ((array)($cfg['options'] ?? []) as $o) {
        if (is_string($o) && trim($o) !== '') {
            $options[] = trim($o);
        }
    }
    return [
        'support_thinking' => ($cfg['support_thinking'] ?? false) === true,
        'options'          => array_values(array_unique($options)),
        'default_level'    => is_string($cfg['default_level'] ?? null) ? $cfg['default_level'] : null,
    ];
}

/**
 * 解析 models.json。
 * @return array{ok:bool,models:array,error:string,product:string,functions:array,default_function:string,count:int}
 */
function trae_parse_models_snapshot(string $raw): array
{
    $raw = trim($raw);
    if ($raw === '') {
        return ['ok' => false, 'models' => [], 'error' => '内容为空', 'product' => '', 'functions' => [], 'default_function' => '', 'count' => 0];
    }
    if (strlen($raw) > 8 * 1024 * 1024) {
        return ['ok' => false, 'models' => [], 'error' => '文件过大（上限 8MB）', 'product' => '', 'functions' => [], 'default_function' => '', 'count' => 0];
    }
    $doc = json_decode($raw, true);
    if (!is_array($doc)) {
        return ['ok' => false, 'models' => [], 'error' => '不是合法 JSON', 'product' => '', 'functions' => [], 'default_function' => '', 'count' => 0];
    }
    $list = $doc['models'] ?? null;
    if (!is_array($list)) {
        return [
            'ok' => false, 'models' => [], 'product' => '', 'functions' => [], 'default_function' => '', 'count' => 0,
            'error' => '缺少 models 数组：这看起来不是导出脚本产出的 models.json（storage.json 请用「上传凭据文件」）',
        ];
    }
    $out = [];
    foreach ($list as $m) {
        if (!is_array($m)) {
            continue;
        }
        $id = trim((string)($m['id'] ?? ''));
        if ($id === '') {
            continue;
        }
        // 档位声明按 function 分组（同一模型在不同槽位支持度不同，不能只留一份）
        $efforts = [];
        foreach ((array)($m['reasoningByGroup'] ?? []) as $fn => $cfg) {
            if (is_array($cfg)) {
                $efforts[(string)$fn] = trae_effort_config($cfg);
            }
        }
        // 「这个模型在任一槽位支持思考」与「合并后的档位集合」供前端快速展示
        $anySupport = false;
        $allOptions = [];
        foreach ($efforts as $e) {
            if ($e['support_thinking'] === true) {
                $anySupport = true;
                foreach ($e['options'] as $o) {
                    $allOptions[$o] = true;
                }
            }
        }
        $out[] = [
            'id'             => $id,
            'name'           => trim((string)($m['name'] ?? '')) !== '' ? (string)$m['name'] : $id,
            'vision'         => ($m['supportsImages'] ?? false) === true,
            'context_window' => (int)($m['contextWindow'] ?? 0),
            'max_tokens'     => (int)($m['maxTokens'] ?? 0),
            'groups'         => array_values(array_map('strval', (array)($m['groups'] ?? []))),
            'reasoning'      => $anySupport,
            'effort_options' => array_keys($allOptions),
            'effort_by_function' => $efforts,
            'multiplier'     => null,
        ];
    }
    return [
        'ok'               => true,
        'models'           => $out,
        'error'            => '',
        'product'          => (string)($doc['product'] ?? ''),
        'functions'        => array_values(array_map('strval', (array)($doc['functions'] ?? []))),
        'default_function' => (string)($doc['defaultFunction'] ?? ''),
        'count'            => count($out),
    ];
}
