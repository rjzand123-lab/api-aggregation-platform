<?php
/**
 * 后台「质量保障」配置路由（模块 A–E 的开关，见 docs/MODEL_QUALITY_GUARD_DESIGN.md 13 章）
 *
 * 从 api/admin-routes/settings.php 拆出：该文件已 210 行，质量开关自成一组，
 * 与「会话/营销/命名/调试」等既有分组没有耦合。
 *
 * 约定：
 *   - 只接受 13.1 列出的 7 个键，其余一律拒绝（白名单）；
 *   - 每个值都要做范围校验，非法值直接 400，绝不写入半个脏配置；
 *   - 写入后清 quality-config 的静态缓存没有意义（它只在单次请求内存活），
 *     因此这里不做任何缓存清理。
 *
 * 关联：api/admin.php（路由白名单）、static/js/admin-settings-quality.js（前端卡片）、
 *       common/quality-config.php（读取方）。
 */
declare(strict_types=1);

/** 质量开关的契约：键 => [最小值, 最大值, 说明] */
function quality_setting_spec(): array
{
    return [
        'context_guard_mode'        => [0, 2,     '上下文模式：0 透明 / 1 平衡 / 2 保护'],
        'context_guard_warn_tokens' => [1, 100000000, '超此估算 token 数记录告警'],
        'model_identity_guard'      => [0, 1,     '模型身份保护：0 记录 only / 1 记录+阻断'],
        'protocol_validate'         => [0, 1,     '协议校验：0 只记录 / 1 记录+拦截非法 tool 配对'],
        'param_guard'               => [0, 1,     '参数分级：0 现状 / 1 分级（P3 拒绝）'],
        'response_integrity'        => [0, 1,     '响应完整性：0 不落状态 / 1 五类状态落库'],
        'quality_log_fields'        => [0, 1,     '诊断字段：0 不写 / 1 写（纯增列）'],
    ];
}

if ($route === 'quality_settings') {
    $keys = array_keys(quality_setting_spec());
    $out = [];
    foreach ($keys as $k) {
        $out[$k] = quality_switch($k);
    }
    // 附带「当前有多少模型已配置上下文窗口 / 能力」，让运营知道模块 A 是否真的可用
    $meta = ['models_total' => 0, 'with_window' => 0, 'with_tools' => 0, 'with_mode' => 0];
    try {
        foreach (db()->query('SELECT context_window, supports_tools, context_mode FROM model_meta') as $r) {
            $meta['models_total']++;
            if (!empty($r['context_window'])) { $meta['with_window']++; }
            if ($r['supports_tools'] !== null && $r['supports_tools'] !== '') { $meta['with_tools']++; }
            if ($r['context_mode'] !== null && $r['context_mode'] !== '') { $meta['with_mode']++; }
        }
    } catch (Throwable $e) {
        // 列未迁移时只少个统计，不影响开关读写
    }
    api_ok(['settings' => $out, 'meta' => $meta]);
}

if ($route === 'quality_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $spec = quality_setting_spec();
    $writes = [];
    // 只处理显式传入的键：允许一次改一个开关（前端是「切换即保存」）
    foreach ($spec as $key => [$min, $max, $label]) {
        if (!array_key_exists($key, $b)) { continue; }
        $raw = $b[$key];
        if (!is_numeric($raw)) { api_err($label . '：必须是数字'); }
        $v = (int)$raw;
        if ($v < $min || $v > $max) {
            api_err($label . '：取值需在 ' . $min . '~' . $max . ' 之间');
        }
        $writes[$key] = $v;
    }
    if ($writes === []) { api_err('没有要保存的配置项'); }
    foreach ($writes as $key => $v) {
        setting_put($key, (string)$v);
    }
    api_ok(['saved' => $writes]);
}