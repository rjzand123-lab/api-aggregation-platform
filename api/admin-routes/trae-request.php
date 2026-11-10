<?php
/**
 * Trae 路由的请求解析辅助（管理员）
 *
 * php://input 只能读一次，而 Trae 的几个路由既要取 raw（凭据/models.json 内容）
 * 又要取 credential 字段，必须共用同一次解析结果，否则第二次读到空串。
 * 拆成独立文件，供 trae.php / trae-billing.php 共用。
 *
 * 关联：api/admin-routes/trae.php、api/admin-routes/trae-billing.php
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/trae-vault-parse.php';
require_once __DIR__ . '/../../common/trae-auth.php';

/**
 * 请求体缓存：php://input 只能读一次，而本文件既要取 raw 又要取 credential，
 * 必须共用同一次解析结果，否则第二次读到空串。
 */
function trae_request_json(): ?array
{
    static $done = false;
    static $cache = null;
    if (!$done) {
        $cache = json_body();
        $done = true;
    }
    return $cache;
}

/** 是否 multipart（此时字段在 $_POST/$_FILES，php://input 不是 JSON） */
function trae_is_multipart(): bool
{
    return str_contains(strtolower((string)($_SERVER['CONTENT_TYPE'] ?? '')), 'multipart/form-data');
}

/** 从 multipart 表单或 JSON body 取一个字段 */
function trae_request_field(string $name): string
{
    if (trae_is_multipart()) {
        return (string)($_POST[$name] ?? '');
    }
    $b = trae_request_json();
    return is_array($b) ? (string)($b[$name] ?? '') : '';
}

/**
 * 取 multipart 上传文件的临时路径（state.vscdb 要用 PDO 直接打开，不能只读内容）。
 * 大小上限放宽到 64MB：VSCode 系客户端的 state.vscdb 常见十几 MB。
 * @return array{path:string,name:string}|null
 */
function trae_request_file(): ?array
{
    if (!trae_is_multipart() || empty($_FILES['file']) || !is_array($_FILES['file'])) {
        return null;
    }
    $f = $_FILES['file'];
    if (($f['error'] ?? UPLOAD_ERR_NO_FILE) !== UPLOAD_ERR_OK) {
        api_err('文件上传失败（错误码 ' . (int)($f['error'] ?? -1) . '）', 400);
    }
    if ((int)($f['size'] ?? 0) > 64 * 1024 * 1024) {
        api_err('文件过大（上限 64MB）', 400);
    }
    $path = (string)($f['tmp_name'] ?? '');
    if ($path === '' || !is_file($path)) {
        api_err('上传文件不可读，请重试', 400);
    }
    return ['path' => $path, 'name' => (string)($f['name'] ?? '')];
}

/** 取原始文本：优先 multipart 上传文件，其次 raw 字段 */
function trae_request_raw(): string
{
    if (trae_is_multipart()) {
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
    $b = trae_request_json();
    return is_array($b) ? (string)($b['raw'] ?? '') : '';
}

/** 从请求取 Trae 凭据：优先 credential 内联，其次 source_id 查库解密 */
function trae_route_credential(array $b): array
{
    $raw = (string)($b['credential'] ?? '');
    $keyId = (int)($b['source_id'] ?? 0);
    if ($raw === '' && $keyId > 0) {
        $st = db()->prepare('SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1');
        $st->execute([$keyId]);
        $kv = $st->fetchColumn();
        if ($kv) {
            $raw = key_decrypt((string)$kv);
        }
    }
    $raw = trim($raw);
    if ($raw === '') {
        api_err('缺少凭据：请先上传 Trae 凭据文件', 400);
    }
    $cred = trae_parse_credential_json($raw);
    if ($cred === null) {
        api_err('Trae 凭据格式不对：请重新上传 storage.json', 400);
    }
    $err = trae_credential_error($cred);
    if ($err !== '') {
        api_err($err, 400);
    }
    return $cred;
}
