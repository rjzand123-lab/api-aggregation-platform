<?php
/**
 * mihomo 节点操作：自动切换
 * 被 common/proxy-mihomo.php require。
 * 注：节点延迟测速已由前端走 proxy/mihomo-direct.php 直连（一次性 token），
 * 不再经 PHP 侧 mihomo_api 转发，原 mihomo_delay 系列函数已删除。
 */
declare(strict_types=1);

/**
 * 自动切换到 AI服务 分组的下一个可用节点（用于走代理请求连接失败时自动换节点重试）。
 * 从当前选中节点开始，在分组节点列表里向后找下一个「非当前选中」的节点并切换。
 * 带并发锁 + 频率限制：30 秒内最多自动切换一次，避免多个并发请求频繁切节点导致
 * 正在用旧节点的其他会话连接被重置（表现为"请求中途自动结束"）。
 * @return string|null 切换成功返回新节点名；无可用节点/未运行/被限频返回 null
 */
function mihomo_switch_next(): ?string
{
    // 并发锁 + 频率限制：同一时刻只允许一个请求切换节点，且 30 秒内最多一次
    $lockFile = dirname(__DIR__) . '/proxy/node_switch.lock';
    $fp = @fopen($lockFile, 'c+');
    if (!$fp) {
        return null;
    }
    if (!flock($fp, LOCK_EX | LOCK_NB)) {
        fclose($fp);
        return null; // 已有请求正在切换节点
    }
    $last = (int)trim((string)@file_get_contents($lockFile));
    if (time() - $last < 30) {
        flock($fp, LOCK_UN);
        fclose($fp);
        return null; // 切换太频繁，跳过本次
    }
    @file_put_contents($lockFile, (string)time());

    $group = 'AI服务';
    $cur = mihomo_api('/proxies/' . rawurlencode($group));
    $next = null;
    if (is_array($cur)) {
        $now = (string)($cur['now'] ?? '');
        $all = $cur['all'] ?? [];
        if (is_array($all) && $all) {
            $start = array_search($now, $all, true);
            $n = count($all);
            for ($i = 1; $i <= $n; $i++) {
                $idx = ($start === false) ? ($i - 1) : ($start + $i) % $n;
                $candidate = (string)$all[$idx];
                if ($candidate === $now) {
                    continue;
                }
                if (mihomo_select($group, $candidate)) {
                    $next = $candidate;
                    break;
                }
            }
        }
    }
    flock($fp, LOCK_UN);
    fclose($fp);
    return $next;
}
