<?php
/**
 * 反代（Trae）渠道操作路由（管理员）
 *
 *   trae_cred_parse  上传/粘贴 Trae 凭据文件 → 服务端解密并归一成最小凭据 JSON
 *   trae_probe       用凭据做一次只读探测（模型目录 + 连通性校验）
 *
 * 支持 multipart 文件上传（field=file）与纯文本粘贴（field=raw）两种入参；
 * 也兼容前端把文件内容读成字符串后放进 raw。
 *
 * 安全：全部 POST + 管理员会话 + CSRF；上传大小 8MB 上限；只做纯解析，
 *       token 不写日志、不落盘；响应只回凭据 JSON（这是管理员要保存的内容）。
 *
 * 关联：common/trae-vault.php、common/trae-catalog.php、api/admin.php
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/trae-vault.php';
require_once __DIR__ . '/../../common/trae-catalog.php';

/**
 * 从 multipart 上传 / 表单字段 / JSON body 取原始文本。
 * 注意：multipart/form-data 时 php://input 不是 JSON，不能调 api_body()（会 400）。
 */
function trae_request_raw(): string
{
    $isMultipart = str_contains(strtolower((string)($_SERVER['CONTENT_TYPE'] ?? '')), 'multipart/form-data');
    if ($isMultipart) {
        if (!empty($_FILES['file']) && is_array($_FILES['file'])) {
            $f = $_FILES['file'];
            if (($f['error'] ?? UPLOAD_ERR_NO_FILE) !== UPLOAD_ERR_OK) {
                api_err('文件上传失败（错误码 ' . (int)($f['error'] ?? -1) . '）', 400);
            }
            if ((int)($f['size'] ?? 0) > 8 * 1024 * 1024) {
                api_err('文件过大（上限 8MB）', 400);
            }
            $data = file_get_contents((string)$f['tmp_name']);
            return is_string($data) ? $data : '';
        }
        return (string)($_POST['raw'] ?? '');
    }
    $b = api_body();
    return (string)($b['raw'] ?? '');
}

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

// ---------- 只读探测 / 模型目录 ----------
if ($route === 'trae_probe') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $keyId = (int)($b['source_id'] ?? 0);
    $raw = (string)($b['credential'] ?? '');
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
        'count'   => (int)$r['count'],
        'models'  => $r['models'],
        'message' => '凭据可用，已返回 ' . (int)$r['count'] . ' 个兜底模型（可手动增删）',
    ]);
}
