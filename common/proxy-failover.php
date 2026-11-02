<?php
/**
 * 代理故障切换逻辑：源内密钥随机化、同源换模型、换备用源
 */
declare(strict_types=1);

require_once __DIR__ . '/router.php';
require_once __DIR__ . '/proxy-config.php';
require_once __DIR__ . '/proxy-mihomo.php';
require_once __DIR__ . '/proxy-retry.php';

/**
 * 带故障切换的转发：随机主备 + 自动切换。
 * 层级：① 源内密钥随机起始使用（每次请求随机挑一个先试，失败换下一个；避免总是先打第一个 Key 导致其先被限流）
 *       ② 同源换模型（仅在 $allowModelSwitch=true 即「自动选模型」时启用；当前模型所有密钥失败 → 尝试源内其他模型）
 *       ③ 源内全失败 → 换下一个可用源（同档位/自有源，且必须支持同一客户端模型）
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
    // 仅流式（有 SSE 注释行保活）才允许 429 挂起 sleep 重试；非流式 429 快速失败，避免同步阻塞 PHP worker
    $retryDeadline = ($stream && SOURCE_KEY_RETRY_MAX > 0) ? time() + SOURCE_KEY_RETRY_MAX : 0;

    // 尝试用指定密钥转发；返回结果 + 是否成功
    // 注意：不再在请求路径内调用 source_key_count()，避免 DB 写入阻塞上游响应。
    // 失败计数统一在 log_request() 之后由调用方异步写（fastcgi_finish_request 之后）。
    // 走代理的源：若因连接失败/超时（http==0，节点问题）失败，自动切换 mihomo 节点重试，
    // 最多尝试 PROXY_NODE_MAX_SWITCH 个不同节点；上游返回明确错误（http>0）不切换节点。
    $attempt = function (array $src, ?array $sk, string $keyPlain, array $reqBody) use ($stream, $outProtocol, $repDetect): array {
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
    };

    // ① 源内密钥随机起始尝试（当前模型）；429 会自动重试，直到成功或超时
    $r = try_source_keys($source, $keys, $body, $stream, $outProtocol, $attempt, $lastFail, $retryDeadline);
    if ($r !== null) {
        $r['switched'] = false;
        $r['model'] = $clientModel;
        return $r;
    }

    // ② 同源换模型：当前模型所有密钥失败 → 尝试源内其他模型
    //    仅在「自动选模型」时启用；用户显式指定模型时禁止换模型（否则会把 deepseek 偷换成 glm 等）
    if ($allowModelSwitch) {
        $otherModels = source_other_models($source, $clientModel);
        foreach ($otherModels as $altModel) {
            $altBody = $body;
            $altBody['model'] = source_map_model($source, $altModel);
            $r = try_source_keys($source, $keys, $altBody, $stream, $outProtocol, $attempt, $lastFail, $retryDeadline);
            if ($r !== null) {
                $r['switched'] = true;
                $r['model'] = $altModel;
                return $r;
            }
        }
    }

    // ③ 换下一个可用源（同档位/自有源，支持同一模型）
    $next = pick_source_after($clientModel, (int)$source['id'], $keyType, $userId, $tierHint);
    if ($next !== null) {
        $backupBody = $body;
        $backupBody['model'] = source_map_model($next, $clientModel);
        $r = try_source_keys($next, source_keys_enabled((int)$next['id']), $backupBody, $stream, $outProtocol, $attempt, $lastFail, $retryDeadline);
        if ($r !== null) {
            $r['switched'] = true;
            $r['model'] = $clientModel;
            return $r;
        }
    }

    return [
        'result' => $lastFail ?? ['ok' => false, 'http' => 0, 'body' => '', 'error' => '上游请求失败（无可用密钥）'],
        'source' => $source, 'source_key' => $lastFail['source_key'] ?? null, 'switched' => false, 'usage' => null, 'model' => $clientModel,
    ];
}
