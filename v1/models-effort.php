<?php
/**
 * /v1/models 的思考档位输出（从 v1/models.php 拆出，原文件超 200 行硬上限）。
 *
 * 数据来自 model_meta.effort_json（IDE 快照导入或手工填写）。上游原生档位
 * （light/high/extra_high…）先归一到网关认的客户端档位（low/medium/high/xhigh，
 * 见 v1/request-prep.php 的 normalize_reasoning_effort），再按模型取并集。
 * 未声明的模型不输出该字段 —— 客户端按「不支持档位」处理，行为与改造前一致。
 */
declare(strict_types=1);

/** 上游原生档位 → 客户端档位（网关只认 low/medium/high/xhigh）。 */
function _models_effort_canonical(string $native): ?string
{
    return [
        'light' => 'low', 'low' => 'low', 'minimal' => 'low', 'min' => 'low',
        'medium' => 'medium', 'high' => 'high',
        'extra_high' => 'xhigh', 'xhigh' => 'xhigh', 'max' => 'xhigh', 'maximum' => 'xhigh',
    ][strtolower(trim($native))] ?? null;
}

/**
 * 汇总「模型ID => 客户端档位列表」。
 *
 * @param array $list    /v1/models 的原始条目（含 _sid/_mid/_id 内部字段）
 * @param array $metaAll model_meta_all() 的结果：source_id => model_id => meta
 * @return array<string,string[]> 有档位声明的模型才在结果里
 */
function _models_effort_union(array $list, array $metaAll): array
{
    $union = [];
    foreach ($list as $row) {
        if (($row['id'] ?? '') === 'auto') {
            continue;
        }
        $ej = (string)($metaAll[$row['_sid'] ?? 0][$row['_mid'] ?? '']['effort_json'] ?? '');
        if ($ej === '') {
            continue;
        }
        $d = json_decode($ej, true);
        if (!is_array($d)) {
            continue;
        }
        $native = is_array($d['options'] ?? null) ? $d['options'] : [];
        // by_function 里任一槽位支持思考，就把它的档位并进来（不同槽位支持度可能不同）
        foreach ((array)($d['by_function'] ?? []) as $cfg) {
            if (is_array($cfg) && ($cfg['support_thinking'] ?? false) === true && is_array($cfg['options'] ?? null)) {
                $native = array_merge($native, $cfg['options']);
            }
        }
        $canon = [];
        foreach ($native as $n) {
            $c = _models_effort_canonical((string)$n);
            if ($c !== null) {
                $canon[$c] = true;
            }
        }
        if ($canon === []) {
            continue;
        }
        $key = (string)$row['id'];
        $union[$key] = array_values(array_unique(array_merge($union[$key] ?? [], array_keys($canon))));
    }
    return $union;
}
