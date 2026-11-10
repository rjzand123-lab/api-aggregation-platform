<?php
/** 用户 API 源管理操作路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/rate-limit-codes.php';
require_once __DIR__ . '/../../common/model-identity.php';

if ($route === 'source_save') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $id = (int)($body['id'] ?? 0);
    $name = trim((string)($body['name'] ?? ''));
    $baseUrl = trim((string)($body['base_url'] ?? ''));
    $protocol = (($body['protocol'] ?? '') === 'anthropic') ? 'anthropic' : 'openai';
    $balanceUrl = trim((string)($body['balance_url'] ?? ''));
    $priority = (int)($body['priority'] ?? 100);
    $status = !empty($body['status']) ? 1 : 0;
    $useProxy = !empty($body['use_proxy']) ? 1 : 0;
    // 源级限流状态码：留空=沿用默认 429；填写则必须是逗号分隔的 4xx/5xx。
    // 与管理员端同一套校验（common/rate-limit-codes.php），用户端是攻击面，必须强校验。
    $rateLimitRaw = trim((string)($body['rate_limit_codes'] ?? ''));
    if ($rateLimitRaw !== '') {
        $parsedCodes = rate_limit_codes_parse($rateLimitRaw);
        if ($parsedCodes === null) {
            api_err('限流状态码格式错误：仅支持逗号分隔的 400-599，例如 429,503');
        }
        $rateLimitRaw = $parsedCodes === [] ? '' : implode(',', $parsedCodes);
    }
    $keysIn = is_array($body['keys'] ?? null) ? $body['keys'] : [];
    $models = models_to_json($body['models'] ?? '[]');
    $visionModels = models_to_json($body['vision_models'] ?? '[]');
    $modelMap = json_parse_textarea((string)($body['model_map'] ?? '{}'));
    $extraHeaders = json_parse_textarea((string)($body['extra_headers'] ?? '{}'));
    if ($name === '') { api_err('名称不能为空'); }
    // SSRF 防护（用户端是主要攻击面）：只允许 http/https 公网地址，
    // 挡内网/本机/云元数据/非法协议，详见 common/url-guard.php
    $urlErr = url_guard_error($baseUrl, 'API 地址');
    if ($urlErr !== '') { api_err($urlErr); }
    if ($balanceUrl !== '') {
        $balErr = url_guard_error($balanceUrl, '余额查询URL');
        if ($balErr !== '') { api_err($balErr); }
    }
    if ($modelMap === null || $extraHeaders === null) { api_err('JSON 字段格式错误'); }
    // 模型身份归一：大小写不同但目录里已是同一模型的，合并成目录写法（原写法进 model_map）
    [$models, $visionModels, $modelMap] = model_identity_json($models, $visionModels, $modelMap);
    $cleanKeys = [];
    foreach ($keysIn as $krow) {
        if (!is_array($krow)) continue;
        $note = trim((string)($krow['note'] ?? ''));
        $kv = trim((string)($krow['key_value'] ?? ''));
        if ($kv === '') continue;
        $cleanKeys[] = [
            'kid'    => (int)($krow['id'] ?? 0),
            'note'   => mb_substr($note, 0, 100, 'UTF-8'),
            'key_value' => $kv,
            'enabled' => !empty($krow['enabled']) ? 1 : 0,
        ];
    }
    if (!$cleanKeys) { api_err('至少需要一个上游密钥', 400); }
    $tier = 2;
    // thinking 参数开关（0自动/1总是/2从不）：用户自有源同样适用（见 common/thinking-mode.php）
    require_once __DIR__ . '/../../common/thinking-mode.php';
    $thinkingMode = thinking_mode_norm($body['thinking_mode'] ?? 0);
    $pdo = db();
    $pdo->beginTransaction();
    try {
        if ($id > 0) {
            $stmt = $pdo->prepare(
                'UPDATE api_sources SET name=?, base_url=?, protocol=?, balance_url=?, tier=?, models=?, vision_models=?, model_map=?, extra_headers=?, use_proxy=?, rate_limit_codes=?, thinking_mode=?, priority=?, status=? WHERE id=? AND user_id=?'
            );
            $stmt->execute([$name, $baseUrl, $protocol, $balanceUrl, $tier, $models, $visionModels, $modelMap, $extraHeaders, $useProxy, $rateLimitRaw, $thinkingMode, $priority, $status, $id, (int)$u['id']]);
            if ($stmt->rowCount() === 0) {
                $pdo->rollBack();
                api_err('API源不存在或无权操作', 404);
            }
        } else {
            $pdo->prepare(
                'INSERT INTO api_sources (user_id, name, base_url, protocol, balance_url, tier, models, vision_models, model_map, extra_headers, use_proxy, rate_limit_codes, thinking_mode, priority, status) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)'
            )->execute([(int)$u['id'], $name, $baseUrl, $protocol, $balanceUrl, $tier, $models, $visionModels, $modelMap, $extraHeaders, $useProxy, $rateLimitRaw, $thinkingMode, $priority, $status]);
            $id = (int)$pdo->lastInsertId();
        }
        $existStmt = $pdo->prepare('SELECT id FROM source_keys WHERE source_id = ?');
        $existStmt->execute([$id]);
        $existIds = array_column($existStmt->fetchAll(), 'id');
        $submittedIds = [];
        foreach ($cleanKeys as $ck) {
            if ($ck['kid'] > 0) { $submittedIds[] = $ck['kid']; }
        }
        if ($submittedIds) {
            $placeholders = implode(',', array_fill(0, count($submittedIds), '?'));
            $pdo->prepare("DELETE FROM source_keys WHERE source_id = ? AND id NOT IN ($placeholders)")->execute(array_merge([$id], $submittedIds));
        } else {
            $pdo->prepare('DELETE FROM source_keys WHERE source_id = ?')->execute([$id]);
        }
        $upd = $pdo->prepare('UPDATE source_keys SET note=?, key_value=?, enabled=? WHERE id=? AND source_id=?');
        $ins = $pdo->prepare('INSERT INTO source_keys (source_id, note, key_value, enabled) VALUES (?,?,?,?)');
        foreach ($cleanKeys as $ck) {
            if ($ck['kid'] > 0 && in_array($ck['kid'], $existIds, true)) {
                $upd->execute([$ck['note'], key_encrypt($ck['key_value']), $ck['enabled'], $ck['kid'], $id]);
            } else {
                $ins->execute([$id, $ck['note'], key_encrypt($ck['key_value']), $ck['enabled']]);
            }
        }
        $pdo->commit();
    } catch (Throwable $e) {
        $pdo->rollBack();
        error_log('source_save failed: ' . $e->getMessage()); // 详细原因进服务端日志，不回显给客户端
        api_err('保存失败，请检查输入后重试', 400);
    }
    // 模型标签（model_meta）：{model_id: {is_free, vision, coding, chat}} 全量覆盖
    if (isset($body['model_meta']) && is_array($body['model_meta'])) {
        require_once __DIR__ . '/../../common/model-meta.php';
        model_meta_save($id, $body['model_meta']);
    }
    // 路由索引同步：用户自有源写入后重建 abilities（失败只记日志，不影响业务结果）
    try {
        require_once __DIR__ . '/../../common/abilities.php';
        abilities_rebuild($id);
    } catch (Throwable $e) {
        error_log('abilities_rebuild failed: ' . $e->getMessage());
    }
    cache_clear('sources');
    api_ok(['id' => $id]);
}

if ($route === 'source_toggle' || $route === 'source_delete') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $id = (int)($body['id'] ?? 0);
    $pdo = db();
    if ($route === 'source_toggle') {
        $stmt = $pdo->prepare('UPDATE api_sources SET status = 1 - status WHERE id = ? AND user_id = ?');
        $stmt->execute([$id, (int)$u['id']]);
        if ($stmt->rowCount() === 0) { api_err('API源不存在或无权操作', 404); }
    } else {
        $pdo->beginTransaction();
        try {
            $pdo->prepare('DELETE FROM source_keys WHERE source_id = ?')->execute([$id]);
            $stmt = $pdo->prepare('DELETE FROM api_sources WHERE id = ? AND user_id = ?');
            $stmt->execute([$id, (int)$u['id']]);
            if ($stmt->rowCount() === 0) {
                $pdo->rollBack();
                api_err('API源不存在或无权操作', 404);
            }
            $pdo->commit();
        } catch (Throwable $e) {
            $pdo->rollBack();
            api_err('删除失败', 400);
        }
    }
    // 路由索引同步：用户自有源停用/删除后重建该渠道的 abilities 行
    try {
        require_once __DIR__ . '/../../common/abilities.php';
        abilities_rebuild($id);
    } catch (Throwable $e) {
        error_log('abilities_rebuild failed: ' . $e->getMessage());
    }
    cache_clear('sources');
    api_ok();
}
