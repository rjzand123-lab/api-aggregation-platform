<?php
/**
 * 代理故障切换逻辑：源内密钥随机化、同源换模型、多备源遍历、源级冷却回写
 */
declare(strict_types=1);

require_once __DIR__ . '/router.php';
require_once __DIR__ . '/proxy-config.php';
require_once __DIR__ . '/proxy-mihomo.php';
require_once __DIR__ . '/proxy-retry.php';
require_once __DIR__ . '/source-helpers.php';
require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/source-cooldown.php';

/** 备源遍历上限（settings.failover_max_sources，默认 3，夹紧 1-8）。=1 等价旧行为：只试一个备源 */
function failover_max_sources(): int
{
    static $max = null;
    if ($max === null) {
        $max = max(1, min(8, (int)setting_get('failover_max_sources', '3')));
    }
    return $max;
}

/**
 * 带故障切换的转发：随机主备 + 自动切换。
 * 层级：① 源内密钥随机起始使用（每次请求随机挑一个先试，失败换下一个；避免总是先打第一个 Key 导致其先被限流）
 *       ② 同源换模型（仅在 $allowModelSwitch=true 即「自动选模型」时启用；当前模型所有密钥失败 → 尝试源内其他模型）
 *       ③ 源内全失败 → 源级冷却回写 → 按「免费→速度→priority」顺序遍历备源，直到成功或达上限
 *       ④ 流式已输出半截内容时不切换（避免客户端收到两段回复）
 * 注意：用户显式指定模型时 $allowModelSwitch 必须为 false——绝不偷换模型，全失败则返回错误。
 * @param array       $source      优先源
 * @param array       $body        请求体(已按优先源映射为上游模型)
 * @param bool        $stream      是否流式
 * @param string      $clientModel 客户端原始模型名（用于匹配合适的备用源）
 * @param int|null    $keyType     密钥类型（备用源同样严格过滤）
 * @param string      $outProtocol 输出协议 'chat' | 'responses' | 'anthropic'
 * @param int|null    $userId      客户端用户ID（备用源同样优先自有源）
 * @param bool        $allowModelSwitch 是否允许在同源内换模型（仅 auto 模式为 true）
 * @param int|null    $tierHint    请求带档位前缀（free/mid/high）时，备用源也限定同档位；null=不限
 * @param bool        $repDetect   密钥级复读熔断开关：true 时流式输出挂载复读检测（检测到复读死循环强制截断）
 * @return array ['result'=>..., 'source'=>..., 'source_key'=>?array, 'switched'=>bool, 'usage'=>?array, 'model'=>string]
 */
function proxy_with_failover(array $source, array $body, bool $stream, string $clientModel, ?int $keyType = null, string $outProtocol = 'chat', ?int $userId = null, bool $allowModelSwitch = false, ?int $tierHint = null, bool $repDetect = false): array
{
    $keys = source_keys_enabled((int)$source['id']);
    $lastFail = null;
    // 先看还有没有别的源能接：有 → 源内最多等 12s 就切备源；没有 → 才允许等满 90s
    $altCount = 0;
    try {
        $altCount = count(pick_source_all($clientModel, [(int)$source['id']], $keyType, $userId, $tierHint));
    } catch (\Throwable $e) {
        $altCount = 0;
    }
    // 有备源可切时 **完全不等待**：主源密钥全在冷却就立刻返回、马上切备源。
    // 等待只在「没有别的源能接」时才有意义（否则白等十几秒，用户体感就是没反应）。
    $retryMax = $altCount > 0 ? 0 : SOURCE_KEY_RETRY_MAX;
    // 仅流式（有 SSE 注释行保活）才允许 429 挂起 sleep 重试；非流式 429 快速失败，避免同步阻塞 PHP worker
    $retryDeadline = ($stream && $retryMax > 0) ? time() + $retryMax : 0;
    // 单次源尝试：请求 + 走代理源连接失败时自动切 mihomo 节点（上游明确错误 http>0 不切节点）
    $attempt = static function (array $src, ?array $sk, string $keyPlain, array $reqBody) use ($stream, $outProtocol, $repDetect): array {
        return failover_attempt_call($src, $sk, $keyPlain, $reqBody, $stream, $outProtocol, $repDetect);
    };

    // ① 优先源：源内随机密钥（流式可 429 挂起）+ auto 模式同源换模型；彻底失败时写源冷却
    $r = failover_try_source($source, $body, $stream, $clientModel, $outProtocol, $keys, $attempt, $allowModelSwitch, $retryDeadline, $lastFail);
    if ($r !== null) {
        source_cooldown_clear((int)$source['id']); // 成功一次即解除冷却
        $r['switched'] = $r['switched'] ?? false;
        $r['model'] = $r['model'] ?? $clientModel;
        return $r;
    }

    // ② 多备源遍历：逐个尝试未试过的源，最多 failover_max_sources 个备源（=1 即只试一个）
    $r = failover_try_backups($source, $body, $stream, $clientModel, $keyType, $outProtocol, $userId, $tierHint, $attempt, $lastFail);
    if ($r !== null) {
        return $r;
    }

    return [
        'result' => $lastFail ?? ['ok' => false, 'http' => 0, 'body' => '', 'error' => '上游请求失败（无可用密钥）'],
        'source' => $source, 'source_key' => $lastFail['source_key'] ?? null, 'switched' => false, 'usage' => null, 'model' => $clientModel,
    ];
}

/**
 * 尝试一个源直到彻底失败：源内随机密钥（429 挂起重试）→ auto 模式同源换模型。
 * 成功返回结果；彻底失败返回 null，并按最终状态写源级冷却（参数错误等不冷却）。
 */
function failover_try_source(array $src, array $body, bool $stream, string $clientModel, string $outProtocol, array $keys, callable $attempt, bool $allowModelSwitch, int $retryDeadline, ?array &$lastFail): ?array
{
    $lastFail = null; // 失败结果只反映本源，避免沿用一个源的错误去标记冷却
    $r = try_source_keys($src, $keys, $body, $stream, $outProtocol, $attempt, $lastFail, $retryDeadline);
    if ($r !== null) {
        return $r;
    }
    // 同源换模型：仅在「自动选模型」时启用；显式指定模型时禁止换模型（否则会把 deepseek 偷换成 glm 等）
    if ($allowModelSwitch) {
        foreach (source_other_models($src, $clientModel) as $altModel) {
            $altBody = $body;
            $altBody['model'] = source_map_model($src, $altModel);
            $r = try_source_keys($src, $keys, $altBody, $stream, $outProtocol, $attempt, $lastFail, $retryDeadline);
            if ($r !== null) {
                $r['switched'] = true;
                $r['model'] = $altModel;
                return $r;
            }
        }
    }
    // 密钥级冷却 / 账号积分用完导致本轮没真正打上游：不延长源级冷却
    // （否则源会一直被续命成永久冷却；积分恢复后应立刻可用）
    if (!empty($lastFail['key_cooldown']) || !empty($lastFail['no_credit'])) {
        return null;
    }
    // 该源彻底失败：限流 / 401 / 403 / 5xx 才冷却；400 参数错、http=0 网络错不冷却
    source_cooldown_on_failure($src, $lastFail);
    return null;
}

/**
 * 多备源遍历：按「免费→速度→priority」顺序逐个尝试未尝试过的源，
 * 最多 failover_max_sources 个备源；每个备源仍走完整过滤（档位/权限/模型/限流/冷却）。
 * 429 挂起等待只属于第一个源：备源传 retryDeadline=0，不 sleep（避免备源再耗 240s）。
 */
function failover_try_backups(array $source, array $body, bool $stream, string $clientModel, ?int $keyType, string $outProtocol, ?int $userId, ?int $tierHint, callable $attempt, ?array &$lastFail): ?array
{
    $tried = [(int)$source['id']]; // 已尝试过的源 id（主源已试）
    $max = failover_max_sources();
    while (count($tried) <= $max) { // 主源计 1 个，再加最多 $max 个备源
        $candidates = pick_source_all($clientModel, $tried, $keyType, $userId, $tierHint);
        if (!$candidates) {
            break;
        }
        $next = $candidates[0];
        $tried[] = (int)$next['id'];
        $backupBody = $body;
        $backupBody['model'] = source_map_model($next, $clientModel);
        $keys = source_keys_enabled((int)$next['id']);
        $r = failover_try_source($next, $backupBody, $stream, $clientModel, $outProtocol, $keys, $attempt, false, 0, $lastFail);
        if ($r !== null) {
            source_cooldown_clear((int)$next['id']);
            $r['switched'] = true;
            $r['model'] = $r['model'] ?? $clientModel;
            return $r;
        }
    }
    return null;
}

/**
 * 单次上游请求（原 proxy_with_failover 内的闭包，提为顶层函数以满足单函数行数约束）。
 * 走代理的源：若因连接失败/超时（http==0，节点问题）失败，自动切换 mihomo 节点重试，
 * 最多尝试 PROXY_NODE_MAX_SWITCH 个不同节点；上游返回明确错误（http>0）不切换节点。
 */
function failover_attempt_call(array $src, ?array $sk, string $keyPlain, array $reqBody, bool $stream, string $outProtocol, bool $repDetect): array
{
    // WorkBuddy 源需要密钥 id 才能把刷新后的 token 回写到对应 source_keys 行
    $src['_key_id'] = $sk !== null ? (int)($sk['id'] ?? 0) : 0;
    $usageRef = null;
    $result = forward_request($src, $keyPlain, $reqBody, $stream, $outProtocol, $repDetect, $usageRef);
    if (!$result['ok'] && (int)$result['http'] === 0 && !empty($src['use_proxy'])) {
        for ($i = 0; $i < PROXY_NODE_MAX_SWITCH; $i++) {
            if (mihomo_switch_next() === null) {
                break; // 无更多可切换节点
            }
            $usageRef = null;
            $result = forward_request($src, $keyPlain, $reqBody, $stream, $outProtocol, $repDetect, $usageRef);
            if ($result['ok'] || (int)$result['http'] !== 0) {
                break; // 成功或上游返回明确错误，停止切换
            }
        }
        // 节点问题（连接失败/超时）且切换后仍失败：给出明确提示
        if (!$result['ok'] && (int)$result['http'] === 0) {
            $result['error'] = '无法连接上游（代理节点不可用）';
        }
    }
    return ['result' => $result, 'usage' => $usageRef];
}
