<?php
/**
 * Trae 思考档位映射：客户端档位 → Trae 线上档位。
 *
 * 从 common/trae-upstream.php 拆出（原文件超 200 行硬上限）；
 * 纯映射函数，无 IO、无状态。
 *
 * Trae 只认 light / high / extra_high 三个值（见插件 TRAE_EFFORT_TO_LEVEL 与
 * 「取错槽位/传错值档位静默失效」的实测记录）。客户端可能传 low/high/xhigh/max
 * 等 pi-ai 风格档位，原样透传会被上游忽略（不报错、只是没效果），所以必须映射。
 *
 * 关联：common/trae-upstream.php（trae_build_request 调用）。
 */
declare(strict_types=1);

/**
 * 通用档位 → Trae 线上档位。
 * 返回 null 表示「不设置档位」（交给上游默认）。
 */
function trae_effort_level(string $effort): ?string
{
    $e = strtolower(trim($effort));
    if ($e === '') {
        return null;
    }
    $map = [
        // 已经是 Trae 线上值：原样使用
        'light'      => 'light',
        'high'       => 'high',
        'extra_high' => 'extra_high',
        // pi-ai / 常见客户端档位
        'minimal'    => 'light',
        'low'        => 'light',
        'medium'     => 'high',
        'xhigh'      => 'extra_high',
        'max'        => 'extra_high',
        'high_plus'  => 'extra_high',
    ];
    return $map[$e] ?? null;
}

/**
 * 结合「模型声明的档位」解析出最终要发给上游的档位。
 *
 * 上游服务端没有档位接口，声明只能来自 IDE 快照导入或人工填写
 * （存 model_meta.effort_json，结构见 model_meta_effort_json）。
 * 未声明时回退 trae_effort_level() 的静态映射 —— 行为与改造前完全一致。
 *
 * @param string      $declaredJson 模型档位声明 JSON（空串=未声明）
 * @param string      $function     当前凭据的 function 槽位
 * @param string|null $requested    客户端请求的档位（可能为 null）
 * @return string|null 上游原生档位（light/high/extra_high…），null=不设置
 */
function trae_effort_resolve(string $declaredJson, string $function, ?string $requested): ?string
{
    $available = [];
    $default = null;
    if ($declaredJson !== '') {
        $declared = json_decode($declaredJson, true);
        if (is_array($declared)) {
            $byFn = is_array($declared['by_function'] ?? null) ? $declared['by_function'] : [];
            $fn = trim($function);
            $cfg = ($fn !== '' && is_array($byFn[$fn] ?? null)) ? $byFn[$fn] : null;
            if ($cfg !== null && ($cfg['support_thinking'] ?? false) === true) {
                $available = array_values(array_filter(array_map('strval', (array)($cfg['options'] ?? [])),
                    static fn($s) => $s !== ''));
                $default = is_string($cfg['default_level'] ?? null) && $cfg['default_level'] !== ''
                    ? $cfg['default_level'] : null;
            }
            // 该槽位没声明 → 用合并后的档位集合兜底
            if ($available === [] && is_array($declared['options'] ?? null)) {
                $available = array_values(array_filter(array_map('strval', $declared['options']),
                    static fn($s) => $s !== ''));
            }
            if ($default === null && is_string($declared['default'] ?? null) && $declared['default'] !== '') {
                $default = $declared['default'];
            }
        }
    }
    // 未声明：回退静态映射，等同于改造前行为
    if ($available === []) {
        return ($requested === null) ? null : trae_effort_level($requested);
    }
    // 客户端没指定：用声明的默认档；默认不可用则取最低档
    if ($requested === null || trim($requested) === '') {
        return ($default !== null && in_array($default, $available, true)) ? $default : $available[0];
    }
    $canon = strtolower(trim($requested));
    // 客户端档位 → 原生档位的偏好序列
    $pref = [
        'low' => ['light', 'low'], 'minimal' => ['light', 'low'], 'min' => ['light', 'low'],
        'medium' => ['high', 'medium'], 'high' => ['high', 'medium'],
        'xhigh' => ['extra_high', 'xhigh', 'high'], 'max' => ['extra_high', 'xhigh', 'high'],
        'maximum' => ['extra_high', 'xhigh', 'high'],
        'none' => ['light'], 'off' => ['light'],
        // 客户端直接传原生档位名时也认（不重复定义 high，已在上方）
        'light' => ['light'], 'extra_high' => ['extra_high'],
    ][$canon] ?? null;
    // 未识别的写法：先按静态映射归一一次再试
    if ($pref === null) {
        $mapped = trae_effort_level($canon);
        if ($mapped !== null) {
            $pref = [$mapped];
        }
    }
    if ($pref !== null) {
        foreach ($pref as $p) {
            if (in_array($p, $available, true)) {
                return $p;
            }
        }
    }
    // 完全无法识别的写法：回到声明默认档（比按高低瞎猜更可预测）
    if (($canon === '' || $pref === null)) {
        return ($default !== null && in_array($default, $available, true)) ? $default : $available[0];
    }
    // 偏好全不命中：按原生档位高低取最接近的（low<medium<high<extra_high）
    $order = ['light' => 0, 'low' => 0, 'medium' => 1, 'high' => 1, 'extra_high' => 2, 'xhigh' => 2];
    $wantRank = ['low' => 0, 'minimal' => 0, 'min' => 0, 'none' => 0, 'off' => 0,
        'medium' => 1, 'high' => 1, 'xhigh' => 2, 'max' => 2, 'maximum' => 2][$canon] ?? 1;
    $best = $available[0];
    $bestDiff = PHP_INT_MAX;
    foreach ($available as $a) {
        $diff = abs(($order[$a] ?? 1) - $wantRank);
        if ($diff < $bestDiff) {
            $bestDiff = $diff;
            $best = $a;
        }
    }
    return $best;
}
