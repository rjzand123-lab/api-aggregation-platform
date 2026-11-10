<?php
/**
 * 反代（Trae）渠道操作路由（管理员）
 *
 *   trae_cred_parse  上传/粘贴 Trae 凭据文件 → 服务端解密并归一成最小凭据 JSON
 *   trae_probe       用凭据做一次只读探测（模型目录 + 倍率 + 连通性校验）
 *   trae_credits     查询剩余积分/额度
 *   trae_checkin     查询/执行每日签到
 *   trae_rates       单独查看模型倍率表
 *   trae_models_import  上传 models.json → 真实模型目录 + 每模型档位声明（上游下发）
 *
 * 支持 multipart 文件上传（field=file）与纯文本粘贴（field=raw）两种入参；
 * 也兼容前端把文件内容读成字符串后放进 raw。
 *
 * 安全：全部 POST + 管理员会话 + CSRF；上传大小 8MB 上限；只做纯解析，
 *       token 不写日志、不落盘；响应只回凭据 JSON（这是管理员要保存的内容）。
 *
 * 关联：common/trae-vault.php、common/trae-catalog.php、common/trae-account.php、
 *       common/trae-rate.php、api/admin.php
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/trae-vault-parse.php';
require_once __DIR__ . '/../../common/trae-catalog.php';
require_once __DIR__ . '/../../common/trae-account.php';
require_once __DIR__ . '/../../common/trae-rate.php';
require_once __DIR__ . '/../../common/trae-models.php';
require_once __DIR__ . '/../../common/trae-vscdb.php';
require_once __DIR__ . '/trae-request.php';

// ---------- 解析凭据文件 ----------
if ($route === 'trae_cred_parse') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $r = trae_parse_credential(trae_request_raw());
    if (!$r['ok']) {
        api_err((string)($r['error'] ?? '解析失败'), 400);
    }
    $cred = $r['credential'];
    api_ok([
        'credential'  => (string)json_encode($cred, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES),
        'source'      => (string)($r['source'] ?? ''),
        'userId'      => (string)($r['userId'] ?? ''),
        'username'    => (string)($r['username'] ?? ''),
        'expiredAt'   => (int)($r['expiredAt'] ?? 0),
        'expired'     => !empty($r['expired']),
        'hasDeviceId' => (string)($cred['deviceId'] ?? '') !== '',
        'message'     => 'Trae 凭据已解析，请保存'
            . (!empty($r['expired']) ? '（⚠ token 已过期，需重新登录后重新上传）' : ''),
    ]);
}

// ---------- 导入 models.json：真实目录 + 档位声明 ----------
if ($route === 'trae_models_import') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    // 自动识别输入：state.vscdb（SQLite，IDE 直接生成，无需插件）或 models.json（导出脚本产物）
    $file = trae_request_file();
    $source = 'models.json';
    $parsed = ['ok' => false];
    if ($file !== null && trae_is_sqlite($file['path'])) {
        $json = trae_vscdb_model_map($file['path']);
        if ($json === null) {
            api_err('这个 state.vscdb 里没有找到模型目录：请确认是 Trae CN 的 User/globalStorage/state.vscdb，且该账号在 IDE 里登录过', 400);
        }
        // Trae CN 的三个能力槽位（旧 SOLO 的分组名不同，传错会丢档位）
        $parsed = trae_parse_model_map($json, ['solo_agent', 'chat_v3', 'builder_v3']);
        $source = 'state.vscdb';
    } else {
        $parsed = trae_parse_models_snapshot(trae_request_raw());
    }
    if (!$parsed['ok']) {
        api_err((string)$parsed['error'], 400);
    }
    // 可选：用当前凭据顺手补倍率（拿不到不影响目录返回）
    $credRaw = trae_request_field('credential');
    $cred = $credRaw !== '' ? trae_parse_credential_json($credRaw) : null;
    if ($cred !== null && trae_credential_error($cred) === '') {
        try {
            $rates = trae_fetch_rates($cred, trae_catalog_functions($cred));
            $map = is_array($rates['map'] ?? null) ? $rates['map'] : [];
            foreach ($parsed['models'] as &$m) {
                if (isset($map[$m['id']])) {
                    $m['multiplier'] = $map[$m['id']]['rate'] ?? null;
                }
            }
            unset($m);
        } catch (Throwable $e) {
            // 倍率失败不影响目录
        }
    }
    $effortCount = 0;
    foreach ($parsed['models'] as $m) {
        if (!empty($m['reasoning'])) {
            $effortCount++;
        }
    }
    api_ok([
        'count'         => (int)$parsed['count'],
        'models'        => $parsed['models'],
        'product'       => (string)($parsed['product'] ?? ''),
        'functions'     => is_array($parsed['functions'] ?? null) ? $parsed['functions'] : [],
        'defaultFunction' => (string)($parsed['default_function'] ?? ''),
        'diag'          => is_array($parsed['diag'] ?? null) ? $parsed['diag'] : [],
        'effortModels'  => $effortCount,
        'source'        => $source,
        'message'       => '已从 ' . $source . ' 导入 ' . (int)$parsed['count'] . ' 个模型'
            . ($effortCount > 0
                ? '（其中 ' . $effortCount . ' 个声明支持思考档位）'
                : '（⚠ 这份快照里没有思考档位声明；可在模型列表的「档位」输入框手工填，如 light,high,extra_high）'),
    ]);
}

// ---------- 只读探测 / 模型目录 ----------
if ($route === 'trae_probe') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $raw = (string)($b['credential'] ?? '');
    $keyId = (int)($b['source_id'] ?? 0);
    if ($raw === '' && $keyId > 0) {
        // 已保存的源：查库解密（管理员列表接口已解密，这里直接取密文再解）
        $st = db()->prepare('SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1');
        $st->execute([$keyId]);
        $kv = $st->fetchColumn();
        if ($kv) {
            $raw = key_decrypt((string)$kv);
        }
    }
    if (trim($raw) === '') {
        api_err('缺少凭据：请先上传 Trae 凭据文件', 400);
    }
    $r = trae_probe_models(['extra_headers' => '', 'use_proxy' => 0], $raw);
    if (!$r['ok']) {
        api_err((string)$r['error'], 400);
    }
    api_ok([
        'count'    => (int)$r['count'],
        'models'   => $r['models'],
        'fallback' => !empty($r['fallback']),
        'message'  => (string)($r['message'] ?? ('凭据可用，已返回 ' . (int)$r['count'] . ' 个模型')),
    ]);
}
