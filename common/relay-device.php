<?php
/**
 * 反代账号设备身份：「一台设备一个账号」
 *
 * 为什么需要：反代渠道借的是官方客户端登录态，上游会把「多账号共用一个设备号」
 * 当成同一台机器反复换号（风控维度），而多个账号的凭据常常是从同一台机器
 * 复制出来的（Trae 两个账号的 deviceId 实测完全相同）。这里按「本机盐 + 账号 ID」
 * 派生**每个账号各不相同**的设备标识，同一账号多次请求保持稳定。
 *
 * 派生算法与服务器上的 WorkBuddy 插件一致（dsh-connect-workbuddy）：
 *   sha256("<namespace>\0<salt>\0<purpose>\0<uid>") 取前 N 位
 *   - WorkBuddy：X-Machine-ID / X-Session-ID 各取 36 位十六进制
 *   - Trae      ：x-device-id 为纯数字，取十六进制字符里的数字拼够 16 位
 *
 * 盐存放在 runtime/relay-device.json（0600、不进 git、nginx 对 /runtime/ 返回 404）。
 * 换盐等于换设备，因此**只生成一次**，之后永不自动轮换。
 *
 * 关联：common/workbuddy-upstream.php、common/workbuddy-billing.php（加设备头）、
 *       common/trae-account.php、common/trae-rate.php（覆盖 x-device-id）。
 */
declare(strict_types=1);

/** 派生命名空间：与插件同值，便于两套实现互相校对 */
const RELAY_DEVICE_NAMESPACE = 'aiapi-relay/device/v1';
/** 盐文件名（运行时目录下，不进仓库） */
const RELAY_DEVICE_FILE = 'relay-device.json';

/** 盐文件路径 */
function relay_device_path(): string
{
    return dirname(__DIR__) . '/runtime/' . RELAY_DEVICE_FILE;
}

/**
 * 读取本机设备盐；不存在时生成一次并落盘。
 * 读不到/写不了时返回空串——调用方据此**整组不发设备头**，绝不现场造临时盐
 * （每次请求都换设备号比不发更容易被判定异常）。
 */
function relay_device_salt(): string
{
    static $cached = null;
    if (is_string($cached)) {
        return $cached;
    }
    $path = relay_device_path();
    $read = static function (string $p) : string {
        $raw = @file_get_contents($p);
        if (!is_string($raw) || $raw === '') {
            return '';
        }
        $j = json_decode($raw, true);
        $salt = is_array($j) ? (string)($j['salt'] ?? '') : '';
        return preg_match('/^[0-9a-f]{64}$/', $salt) === 1 ? $salt : '';
    };
    $salt = $read($path);
    if ($salt === '') {
        // 并发首启：用独占锁，抢不到锁的一方等对方写完再读
        $lock = @fopen($path . '.lock', 'c');
        if ($lock !== false) {
            @flock($lock, LOCK_EX);
            $salt = $read($path); // 双检：可能已被另一个 worker 写好
            if ($salt === '') {
                $salt = bin2hex(random_bytes(32));
                $doc = ['version' => 1, 'salt' => $salt, 'createdAt' => date('c')];
                @file_put_contents($path, json_encode($doc, JSON_UNESCAPED_SLASHES) . "\n");
                @chmod($path, 0600);
            }
            @flock($lock, LOCK_UN);
            @fclose($lock);
            // 锁文件保留不删：删掉会与仍在等待的进程产生竞态（它可能锁住一个已 unlink 的 inode，
            // 于是两个进程各自生成一份盐）。留一个 0 字节锁文件没有副作用，且已进 .gitignore。
        }
    }
    $cached = $salt;
    return $cached;
}

/**
 * 按 账号 + 用途 派生一串十六进制摘要（同一账号同一用途恒定）。
 * @param string $purpose machine / session / trae
 */
function relay_device_digest(string $purpose, string $accountKey): string
{
    $accountKey = trim($accountKey);
    $salt = relay_device_salt();
    if ($accountKey === '' || $salt === '') {
        return '';
    }
    return hash('sha256', RELAY_DEVICE_NAMESPACE . "\0" . $salt . "\0" . $purpose . "\0" . $accountKey);
}

/** WorkBuddy 设备头：机器 ID 与会话 ID 必须是 36 位小写十六进制 */
function relay_device_workbuddy(string $accountKey): array
{
    $machine = relay_device_digest('machine', $accountKey);
    $session = relay_device_digest('session', $accountKey);
    return [
        'machineId' => $machine === '' ? '' : substr($machine, 0, 36),
        'sessionId' => $session === '' ? '' : substr($session, 0, 36),
    ];
}

/** Trae 设备号：上游用 16 位纯数字，取摘要里的数字拼够长度（不足则循环补） */
function relay_device_trae(string $accountKey): string
{
    $hex = relay_device_digest('trae', $accountKey);
    if ($hex === '') {
        return '';
    }
    $digits = (string)preg_replace('/\D/', '', $hex);
    if ($digits === '') {
        return '';
    }
    while (strlen($digits) < 16) {
        $digits .= $digits;
    }
    return substr($digits, 0, 16);
}