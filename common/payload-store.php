<?php
/**
 * 请求载荷落盘存储（请求体 + 上游响应体）
 *
 * 职责：把 /v1 转发的大 JSON 载荷压缩写入 runtime/logs/payload/<日期>/ 下，
 *      数据库 request_logs 只留相对路径（payload_path），避免 MEDIUMTEXT 截断
 *      （老逻辑 mb_substr 到 65535 会切掉 JSON 尾部的 thinking/temperature 等参数）
 *      与库体积膨胀（实测 544 行 ≈ 52MB，1 万请求/天 ≈ 1GB）。
 *
 * 存储格式：单文件 JSON 封装 {"request_body": "...", "upstream_error": "..."}
 *          优先 zstd 压缩（.json.zst），无 zstd 扩展退化 gzip（.json.gz），再退化明文（.json）
 *
 * 开关：settings.payload_log（默认 0=关闭，后台「系统设置」页切换）。关闭时本文件的
 *      payload_write() 不会被调用，网关既不落盘也不存正文，避免纯排障成本。
 *
 * 不截断原则：开启记录后，正文一律完整保存——落盘成功走文件（无大小上限）；
 *      落盘失败降级写库时，单段超 2MB 就分段写 request_payload_parts 表
 *      （payload_chunks 用 mb_strcut 按字节切、UTF-8 安全），拼回与原文一致。
 *
 * 关联文件：
 *   - common/proxy-logger.php          写入载荷（落盘失败时降级写库，见 payload-alert.php）
 *   - common/payload-alert.php         落盘失败降级状态（后台横幅提醒 + 恢复自动清除）
 *   - common/payload-purge.php         保留期/清空清理（本文件不含删除，职责分离）
 *   - api/admin-routes/logs.php        后台详情按需读取、清理日志时同步删文件
 *   - scripts/payload-cleanup.php      cron 保留期清理
 *
 * 安全：目录在 runtime/ 下（nginx 已按 location ~ /(…|runtime)/ 拦截，外部不可访问）；
 *      文件名完全由程序生成（时间戳+随机字节），不含任何外部输入，无路径穿越面。
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';

/** settings 键名：请求载荷记录开关（单一来源，读写/迁移/后台都引用它） */
function payload_log_key(): string
{
    return 'payload_log';
}

/**
 * 是否记录请求载荷（请求体 + 上游错误体）。
 * 默认关闭：每条请求都要压缩写盘且正文常有 MB 级，属于纯排障开销，按需开启。
 * 关闭时后端既不落盘也不往库里存正文，「查看请求」按钮随之消失（has_payload=0）。
 */
function payload_log_enabled(): bool
{
    return setting_get(payload_log_key(), '0') === '1';
}

/**
 * 库内降级单段字节上限（2MB）。
 * 单列存得下就整段存 request_body/upstream_error，存不下则分段写
 * request_payload_parts —— 全链路绝不截断（截断会丢 JSON 尾部的 thinking/temperature）。
 */
function payload_db_chunk_bytes(): int
{
    return 2097152;
}

/** 载荷根目录（绝对路径） */
function payload_root(): string
{
    return dirname(__DIR__) . '/runtime/logs/payload';
}

/**
 * 相对路径 → 绝对路径；非法或越界返回 null。
 * 只接受 "<YYYY-MM-DD>/<文件名>" 形态，杜绝 ../ 与绝对路径注入。
 */
function payload_abs(string $relPath): ?string
{
    $relPath = str_replace('\\', '/', trim($relPath));
    if ($relPath === '' || str_contains($relPath, '..') || str_starts_with($relPath, '/')) {
        return null;
    }
    if (!preg_match('#^\d{4}-\d{2}-\d{2}/[A-Za-z0-9][A-Za-z0-9._-]*$#', $relPath)) {
        return null;
    }
    return payload_root() . '/' . $relPath;
}

/** 压缩：返回 [压缩后内容, 扩展名] */
function payload_encode(string $raw): array
{
    if (function_exists('zstd_compress')) {
        $z = @zstd_compress($raw, 3);
        if (is_string($z) && $z !== '') {
            return [$z, '.zst'];
        }
    }
    if (function_exists('gzencode')) {
        $g = @gzencode($raw, 6);
        if (is_string($g) && $g !== '') {
            return [$g, '.gz'];
        }
    }
    return [$raw, ''];
}

/** 按扩展名解压（读文件用）；失败返回 null */
function payload_decompress(string $raw, string $abs): ?string
{
    if (str_ends_with($abs, '.zst')) {
        if (!function_exists('zstd_uncompress')) {
            return null;
        }
        $s = @zstd_uncompress($raw);
        return is_string($s) ? $s : null;
    }
    if (str_ends_with($abs, '.gz')) {
        $s = @gzdecode($raw);
        return is_string($s) ? $s : null;
    }
    return $raw;
}

/**
 * 写入一次请求的载荷（请求体 + 上游响应体）。
 * @return array{path: ?string, error: ?string} path=相对路径（null 表示未落盘）；error=失败原因（成功为 null）
 * 无任何载荷时返回 [null, null]（不视为失败，不触发降级告警）。
 */
function payload_write(?string $body, ?string $errorBody): array
{
    if ($body === null && $errorBody === null) {
        return ['path' => null, 'error' => null];
    }
    $dir = payload_root() . '/' . date('Y-m-d');
    if (!is_dir($dir) && !@mkdir($dir, 0700, true) && !is_dir($dir)) {
        return ['path' => null, 'error' => '创建载荷目录失败（权限/磁盘）：' . $dir];
    }
    $json = json_encode(
        ['request_body' => $body, 'upstream_error' => $errorBody],
        JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_INVALID_UTF8_SUBSTITUTE
    );
    if (!is_string($json)) {
        return ['path' => null, 'error' => '载荷 JSON 编码失败'];
    }
    [$data, $ext] = payload_encode($json);
    try {
        $rand = bin2hex(random_bytes(4));
    } catch (\Throwable $e) {
        $rand = (string)mt_rand(100000, 999999);
    }
    $name = date('Ymd-His') . '-' . $rand . '.json' . $ext;
    // 先写临时文件再 rename：避免后台读到半截文件
    $tmp = $dir . '/.' . $name . '.tmp';
    if (@file_put_contents($tmp, $data) !== strlen($data)) {
        @unlink($tmp);
        return ['path' => null, 'error' => '载荷写入失败（磁盘满/权限）：' . $dir];
    }
    @chmod($tmp, 0600);
    if (!@rename($tmp, $dir . '/' . $name)) {
        @unlink($tmp);
        return ['path' => null, 'error' => '载荷文件重命名失败：' . $dir];
    }
    return ['path' => date('Y-m-d') . '/' . $name, 'error' => null];
}

/**
 * 读取载荷文件。
 * @return array{request_body: ?string, upstream_error: ?string}|null 文件不存在/损坏返回 null
 */
function payload_read(string $relPath): ?array
{
    $abs = payload_abs($relPath);
    if ($abs === null || !is_file($abs)) {
        return null;
    }
    $raw = @file_get_contents($abs);
    if ($raw === false) {
        return null;
    }
    $plain = payload_decompress($raw, $abs);
    if ($plain === null) {
        return null;
    }
    $d = json_decode($plain, true);
    return is_array($d) ? $d : null;
}

/**
 * 按字节切段（UTF-8 安全：mb_strcut 不会把多字节字符切成两半）。
 * 分段是「不截断」的实现手段：拼回去与原文逐字节一致。
 * @return list<string>
 */
function payload_chunks(string $data): array
{
    $size = payload_db_chunk_bytes();
    $out = [];
    $len = strlen($data);
    for ($off = 0; $off < $len; $off += $size) {
        $piece = mb_strcut($data, $off, $size, 'UTF-8');
        if ($piece === '') {
            break; // 防御：极端编码异常时不死循环
        }
        $out[] = $piece;
    }
    return $out;
}

/**
 * 落盘失败时的库内降级：绝不截断。
 * 单个流 ≤ 单段上限 → 整段返回（写 request_body / upstream_error 列）；
 * 超过 → 该列返回 null，正文改为分段数组，由调用方写 request_payload_parts 表。
 *
 * @return array{0: ?string, 1: ?string, 2: list<array{kind: string, seq: int, chunk: string}>}
 *         0=request_body 1=upstream_error 2=分段列表（空数组表示无需分段）
 */
function payload_db_fallback(?string $body, ?string $errorBody): array
{
    $limit = payload_db_chunk_bytes();
    $inlineBody = null;
    $inlineError = null;
    $parts = [];
    foreach (['request' => $body, 'error' => $errorBody] as $kind => $data) {
        if ($data === null) {
            continue;
        }
        if (strlen($data) <= $limit) {
            if ($kind === 'request') { $inlineBody = $data; } else { $inlineError = $data; }
            continue;
        }
        foreach (payload_chunks($data) as $seq => $piece) {
            $parts[] = ['kind' => $kind, 'seq' => $seq, 'chunk' => $piece];
        }
    }
    return [$inlineBody, $inlineError, $parts];
}

/** 写入分段正文（日志行插入后调用；新行不存在旧分段，直接批量插入） */
function payload_parts_write(int $logId, array $parts): void
{
    if ($logId <= 0 || $parts === []) {
        return;
    }
    $stmt = db()->prepare(
        'INSERT INTO request_payload_parts (log_id, kind, seq, chunk) VALUES (?, ?, ?, ?)'
    );
    foreach ($parts as $p) {
        $stmt->execute([$logId, (string)$p['kind'], (int)$p['seq'], (string)$p['chunk']]);
    }
}

/**
 * 读取分段正文并拼接（降级场景回读）。
 * @return string|null 无分段数据返回 null
 */
function payload_parts_read(int $logId, string $kind): ?string
{
    if ($logId <= 0 || !db_has_table('request_payload_parts')) {
        return null;
    }
    $stmt = db()->prepare(
        'SELECT chunk FROM request_payload_parts WHERE log_id = ? AND kind = ? ORDER BY seq ASC'
    );
    $stmt->execute([$logId, $kind]);
    $rows = $stmt->fetchAll(PDO::FETCH_COLUMN);
    return $rows === [] ? null : implode('', $rows);
}
