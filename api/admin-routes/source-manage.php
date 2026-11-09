<?php
/** 管理员 API 源管理操作路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/rate-limit-codes.php';
require_once __DIR__ . '/../../common/abilities.php';

if ($route === 'source_save') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $id = (int)($b['id'] ?? 0);
    $name = trim((string)($b['name'] ?? ''));
    $baseUrl = trim((string)($b['base_url'] ?? ''));
    $balanceUrl = trim((string)($b['balance_url'] ?? ''));
    // 上游协议白名单：openai（通用）/ anthropic（Messages）/ 已登记的反代协议。
    // 反代以 common/relay.php 的 relay_protocols() 为唯一注册表，新增提供方
    // （workbuddy / qoder / qwen-code…）不再需要逐一改这里的数组。
    require_once __DIR__ . '/../../common/relay.php';
    $protocol = (string)($b['protocol'] ?? '');
    $protocol = ($protocol === 'anthropic' || relay_is_relay_protocol($protocol)) ? $protocol : 'openai';
    // 前端提交 models/vision_models 为数组，直接交给 models_to_json（勿 (string) 强转，会把数组变成字面量 "Array"）
    $modelsJson = models_to_json($b['models'] ?? []);
    if ($modelsJson === null) { api_err('模型列表格式错误'); }
    $visionModels = models_to_json($b['vision_models'] ?? []);
    $modelMap = json_parse_textarea((string)($b['model_map'] ?? '{}'));
    $extraHeaders = json_parse_textarea((string)($b['extra_headers'] ?? '{}'));
    if ($name === '') { api_err('名称不能为空'); }
    // SSRF 防护：只允许 http/https 公网地址，挡内网/本机/云元数据/非法协议（见 common/url-guard.php）
    $urlErr = url_guard_error($baseUrl, 'API 地址');
    if ($urlErr !== '') { api_err($urlErr); }
    if ($balanceUrl !== '') {
        $balErr = url_guard_error($balanceUrl, '余额查询URL');
        if ($balErr !== '') { api_err($balErr); }
    }
    if ($modelMap === null || $extraHeaders === null || $visionModels === null) { api_err('JSON 字段格式错误'); }
    $tier = max(0, min(3, (int)($b['tier'] ?? 0)));
    $priority = max(0, (int)($b['priority'] ?? 100));
    $status = isset($b['status']) ? (int)$b['status'] : 1;
    $useProxy = !empty($b['use_proxy']) ? 1 : 0;
    // 源级限流状态码：留空=沿用默认 429；填写则必须是逗号分隔的 4xx/5xx，
    // 不符合直接拒绝，避免脏值让限流重试判断失效（见 common/rate-limit-codes.php）
    $rateLimitRaw = trim((string)($b['rate_limit_codes'] ?? ''));
    if ($rateLimitRaw !== '') {
        $parsedCodes = rate_limit_codes_parse($rateLimitRaw);
        if ($parsedCodes === null) {
            api_err('限流状态码格式错误：仅支持逗号分隔的 400-599，例如 429,503');
        }
        if ($parsedCodes === []) {
            $rateLimitRaw = ''; // 仅逗号/空白 → 视为未填写，回落默认 429
        } else {
            $rateLimitRaw = implode(',', $parsedCodes); // 归一化：去重、去空格
        }
    }
    $user_id = isset($b['user_id']) && $b['user_id'] !== '' ? (int)$b['user_id'] : null;
    if ($id > 0) {
        $stmt = db()->prepare('UPDATE api_sources SET name=?, base_url=?, protocol=?, balance_url=?, tier=?, models=?, vision_models=?, model_map=?, extra_headers=?, use_proxy=?, rate_limit_codes=?, priority=?, status=?, user_id=? WHERE id=?');
        $stmt->execute([$name, $baseUrl, $protocol, $balanceUrl, $tier, $modelsJson, $visionModels, $modelMap, $extraHeaders, $useProxy, $rateLimitRaw, $priority, $status, $user_id, $id]);
    } else {
        $stmt = db()->prepare('INSERT INTO api_sources (name, base_url, protocol, balance_url, tier, models, vision_models, model_map, extra_headers, use_proxy, rate_limit_codes, priority, status, user_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)');
        $stmt->execute([$name, $baseUrl, $protocol, $balanceUrl, $tier, $modelsJson, $visionModels, $modelMap, $extraHeaders, $useProxy, $rateLimitRaw, $priority, $status, $user_id]);
        $id = (int)db()->lastInsertId();
    }
    if (isset($b['keys']) && is_array($b['keys'])) {
        db()->prepare('DELETE FROM source_keys WHERE source_id = ?')->execute([$id]);
        foreach ($b['keys'] as $k) {
            $note = trim((string)($k['note'] ?? ''));
            $val = trim((string)($k['key_value'] ?? ''));
            if ($val === '') { continue; }
            $enabled = isset($k['enabled']) ? (int)$k['enabled'] : 1;
            $stmt = db()->prepare('INSERT INTO source_keys (source_id, note, key_value, enabled) VALUES (?, ?, ?, ?)');
            $stmt->execute([$id, $note, key_encrypt($val), $enabled]);
        }
    }
    // 模型标签（model_meta）：{model_id: {is_free, vision, coding, chat}} 全量覆盖
    if (isset($b['model_meta']) && is_array($b['model_meta'])) {
        require_once __DIR__ . '/../../common/model-meta.php';
        model_meta_save($id, $b['model_meta']);
    }
    cache_clear('sources');
    // 路由索引重建：写已成功，重建失败只记日志，不得回滚业务
    try {
        abilities_rebuild($id);
    } catch (\Throwable $e) {
        error_log('source_save abilities_rebuild 失败：' . $e->getMessage());
    }
    api_ok(['id' => $id]);
}

if ($route === 'source_delete' || $route === 'source_toggle' || $route === 'source_clone') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $id = (int)($b['id'] ?? 0);
    if ($id <= 0) { api_err('ID 无效'); }
    $rebuildId = $id; // 默认重建本渠道；克隆时改指向新渠道
    if ($route === 'source_delete') {
        db()->prepare('DELETE FROM source_keys WHERE source_id = ?')->execute([$id]);
        db()->prepare('DELETE FROM api_sources WHERE id = ?')->execute([$id]);
    } elseif ($route === 'source_toggle') {
        $stmt = db()->prepare('SELECT status FROM api_sources WHERE id = ?');
        $stmt->execute([$id]);
        $cur = (int)$stmt->fetchColumn();
        db()->prepare('UPDATE api_sources SET status = ? WHERE id = ?')->execute([$cur === 1 ? 0 : 1, $id]);
    } elseif ($route === 'source_clone') {
        $stmt = db()->prepare('SELECT * FROM api_sources WHERE id = ?');
        $stmt->execute([$id]);
        $src = $stmt->fetch();
        if (!$src) { api_err('源不存在'); }
        $stmt = db()->prepare('INSERT INTO api_sources (name, base_url, protocol, balance_url, tier, models, vision_models, model_map, extra_headers, use_proxy, rate_limit_codes, priority, status, user_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)');
        $stmt->execute([
            $src['name'] . ' (副本)',
            $src['base_url'],
            $src['protocol'] ?? 'openai',
            $src['balance_url'],
            $src['tier'],
            $src['models'],
            $src['vision_models'],
            $src['model_map'],
            $src['extra_headers'],
            $src['use_proxy'],
            $src['rate_limit_codes'] ?? '',
            $src['priority'],
            0,
            $src['user_id'],
        ]);
        $newId = (int)db()->lastInsertId();
        $rebuildId = $newId;
        $kstmt = db()->prepare('SELECT note, key_value, enabled FROM source_keys WHERE source_id = ?');
        $kstmt->execute([$id]);
        while ($k = $kstmt->fetch()) {
            $istmt = db()->prepare('INSERT INTO source_keys (source_id, note, key_value, enabled) VALUES (?, ?, ?, ?)');
            $istmt->execute([$newId, $k['note'], $k['key_value'], $k['enabled']]);
        }
    }
    cache_clear('sources');
    // 路由索引重建：删除→清空该渠道行，启停/克隆→重算；失败只记日志，业务已成功
    try {
        abilities_rebuild($rebuildId);
    } catch (\Throwable $e) {
        error_log('source_manage abilities_rebuild 失败：' . $e->getMessage());
    }
    api_ok();
}
