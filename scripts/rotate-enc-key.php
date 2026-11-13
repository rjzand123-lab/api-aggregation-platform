<?php
/**
 * 加密密钥轮换（.keys/enc.key 换新，并把库里所有 v2: 密文重新加密）
 *
 * 为什么需要：旧的 .keys/enc.key 曾在公网可下载（nginx 当时未屏蔽 /.keys/），
 * 应视为已泄露。仅换密钥文件不够——库里旧密文是用旧密钥加密的，必须同步重加密，
 * 否则换钥后所有上游 Key 都解不开（key_decrypt 返回空串 → 全部源不可用）。
 *
 * 安全设计：
 *   1) 双钥并存：旧钥从 --old-key-file 读，新钥从 --new-key-file 读，互不覆盖；
 *   2) 先全量解密校验：任何一行解不开就整体中止，绝不半途写入；
 *   3) 事务写入：全部 UPDATE 在一个事务里，任一行失败整体回滚；
 *   4) 幂等可重入：已是新钥密文的行（用新钥能解开）跳过，重复执行安全；
 *   5) --dry-run 只校验不写库，供上线前确认。
 *
 * 用法：
 *   php scripts/rotate-enc-key.php --new-key-file=/tmp/new.key --dry-run
 *   php scripts/rotate-enc-key.php --new-key-file=/tmp/new.key
 * 旧钥默认从 .keys/enc.key 读取（即当前生效密钥）。
 *
 * 关联：common/crypt.php（key_encrypt/key_decrypt 的实现与 v2: 格式）
 */
declare(strict_types=1);

if (PHP_SAPI !== 'cli') {
    http_response_code(404);
    exit;
}

require_once dirname(__DIR__) . '/common/bootstrap.php';

/** 命令行参数解析：--k=v 形式 */
function rot_arg(string $name, ?string $default = null): ?string
{
    foreach (($GLOBALS['argv'] ?? []) as $a) {
        if (str_starts_with($a, '--' . $name . '=')) {
            return substr($a, strlen($name) + 3);
        }
    }
    return $default;
}

function rot_has_flag(string $name): bool
{
    foreach (($GLOBALS['argv'] ?? []) as $a) {
        if ($a === '--' . $name) {
            return true;
        }
    }
    return false;
}

/** 用指定原始密钥解密 v2: 密文；失败返回 null */
function rot_decrypt_with(string $key32, string $payload): ?string
{
    if (strncmp($payload, 'v2:', 3) !== 0) {
        return $payload; // 历史明文，无需重加密
    }
    $raw = base64_decode(substr($payload, 3), true);
    if ($raw === false || strlen($raw) < 29) {
        return null;
    }
    $iv  = substr($raw, 0, 12);
    $tag = substr($raw, 12, 16);
    $c   = substr($raw, 28);
    $p   = openssl_decrypt($c, 'aes-256-gcm', $key32, OPENSSL_RAW_DATA, $iv, $tag);
    return $p === false ? null : $p;
}

/** 用指定原始密钥加密，返回 v2: 密文 */
function rot_encrypt_with(string $key32, string $plain): string
{
    $iv  = random_bytes(12);
    $tag = '';
    $c   = openssl_encrypt($plain, 'aes-256-gcm', $key32, OPENSSL_RAW_DATA, $iv, $tag);
    if ($c === false) {
        throw new RuntimeException('加密失败');
    }
    return 'v2:' . base64_encode($iv . $tag . $c);
}

/** 把密钥文件内容归一成 32 字节原始密钥（与 common/crypt.php 的 enc_key 完全一致） */
function rot_key_from_file(string $path): string
{
    if (!is_file($path)) {
        throw new RuntimeException("密钥文件不存在: {$path}");
    }
    $raw = trim((string)file_get_contents($path));
    if ($raw === '') {
        throw new RuntimeException("密钥文件为空: {$path}");
    }
    return hash('sha256', $raw, true);
}

// ---------- 读取密钥 ----------
$oldKeyFile = rot_arg('old-key-file', dirname(__DIR__) . '/.keys/enc.key');
$newKeyFile = rot_arg('new-key-file');
$dryRun     = rot_has_flag('dry-run');

if ($newKeyFile === null || $newKeyFile === '') {
    fwrite(STDERR, "缺少 --new-key-file=<新密钥文件路径>\n");
    exit(1);
}

$oldKey = rot_key_from_file($oldKeyFile);
$newKey = rot_key_from_file($newKeyFile);

if (hash_equals($oldKey, $newKey)) {
    fwrite(STDERR, "新旧密钥相同，无需轮换\n");
    exit(1);
}

echo "旧钥: {$oldKeyFile}\n新钥: {$newKeyFile}\n模式: " . ($dryRun ? 'DRY-RUN（不写库）' : '实际执行') . "\n\n";

// ---------- 待处理清单 ----------
// 只处理真正用 key_encrypt 加密的列（relay_account_state.account_key 是明文 uid 标识，不含在内）
$targets = [
    ['table' => 'source_keys', 'col' => 'key_value', 'pk' => 'id'],
    ['table' => 'api_sources', 'col' => 'api_key',  'pk' => 'id'],
];

$plan = [];   // [table, col, pk, id, newCipher]
$stat = ['total' => 0, 'alreadyNew' => 0, 'toRotate' => 0, 'plain' => 0, 'failed' => 0];

foreach ($targets as $t) {
    $table = $t['table'];
    $col   = $t['col'];
    $pk    = $t['pk'];
    if (!db_has_column($table, $col)) {
        echo "[跳过] {$table}.{$col} 不存在\n";
        continue;
    }
    $rows = db()->query("SELECT `{$pk}` AS id, `{$col}` AS val FROM `{$table}` ORDER BY `{$pk}`")->fetchAll();
    foreach ($rows as $r) {
        $id  = (int)$r['id'];
        $val = (string)$r['val'];
        if ($val === '') {
            continue;
        }
        $stat['total']++;
        if (strncmp($val, 'v2:', 3) !== 0) {
            $stat['plain']++; // 历史明文：直接用新钥加密
            if (!$dryRun) {
                $plan[] = [$table, $col, $pk, $id, rot_encrypt_with($newKey, $val)];
            }
            $stat['toRotate']++;
            continue;
        }
        // 已能用新钥解开 → 说明已轮换过（幂等）
        if (rot_decrypt_with($newKey, $val) !== null) {
            $stat['alreadyNew']++;
            continue;
        }
        // 必须能用旧钥解开，否则视为数据损坏，整体中止
        $plain = rot_decrypt_with($oldKey, $val);
        if ($plain === null) {
            $stat['failed']++;
            fwrite(STDERR, "  !! {$table}.{$col} id={$id} 旧钥也无法解密，数据可能已损坏\n");
            continue;
        }
        $stat['toRotate']++;
        if (!$dryRun) {
            $plan[] = [$table, $col, $pk, $id, rot_encrypt_with($newKey, $plain)];
        }
    }
}

printf("扫描 %d 行：待轮换 %d，已是新钥 %d，历史明文 %d，无法解密 %d\n\n",
    $stat['total'], $stat['toRotate'], $stat['alreadyNew'], $stat['plain'], $stat['failed']);

if ($stat['failed'] > 0) {
    fwrite(STDERR, "存在无法解密的数据，已中止（未写入任何内容）\n");
    exit(2);
}

if ($dryRun) {
    echo "DRY-RUN 结束，未修改数据库。\n";
    exit(0);
}

if ($plan === []) {
    echo "无需轮换（全部已是新钥密文）。\n";
    exit(0);
}

// ---------- 事务写入 ----------
$pdo = db();
$pdo->beginTransaction();
try {
    $done = 0;
    foreach ($plan as [$table, $col, $pk, $id, $newCipher]) {
        $st = $pdo->prepare("UPDATE `{$table}` SET `{$col}` = ? WHERE `{$pk}` = ?");
        $st->execute([$newCipher, $id]);
        if ($st->rowCount() !== 1) {
            throw new RuntimeException("更新 {$table}.{$col} id={$id} 影响行数异常");
        }
        $done++;
    }
    // 写入后回读校验：逐行用新钥解密，必须与轮换前的明文一致（此处用新钥自检格式）
    foreach ($plan as [$table, $col, $pk, $id, $newCipher]) {
        $st = $pdo->prepare("SELECT `{$col}` AS v FROM `{$table}` WHERE `{$pk}` = ?");
        $st->execute([$id]);
        $v = (string)$st->fetchColumn();
        if ($v !== $newCipher || rot_decrypt_with($newKey, $v) === null) {
            throw new RuntimeException("回读校验失败 {$table}.{$col} id={$id}");
        }
    }
    $pdo->commit();
    printf("轮换完成：%d 行已用新钥重新加密，回读校验通过。\n", $done);
    echo "\n下一步：把新密钥文件替换到 .keys/enc.key（权限 600、属主 www:www）\n";
} catch (Throwable $e) {
    $pdo->rollBack();
    fwrite(STDERR, "轮换失败已回滚：" . $e->getMessage() . "\n");
    exit(3);
}
