<?php
/**
 * 代理重试逻辑：429 限流重试、密钥随机化、故障切换
 */
declare(strict_types=1);

require_once __DIR__ . '/upstream-error-hint.php';

require_once __DIR__ . '/router.php';
require_once __DIR__ . '/proxy-config.php';
require_once __DIR__ . '/proxy-mihomo.php';
require_once __DIR__ . '/rate-limit-codes.php';
require_once __DIR__ . '/key-cooldown.php';
require_once __DIR__ . '/upstream-sanitize.php';
require_once __DIR__ . '/relay-credit-gate.php';

/**
 * 尝试用源内所有密钥转发请求。
 * 成功返回结果数组，失败返回 null 并将最后错误写入 $lastFail 引用。
 * 注意：HTTP 429(限流)/5xx(服务端错误) 必须换 Key，不应短路返回。
 * 多 Key 时每次调用随机打乱起始顺序（shuffle 作用于参数拷贝，不影响调用方），
 * 把请求负载分散到全部 Key 上，避免顺序主备下第一个 Key 先被限流后，
 * 每次请求都先白打一次 429 才切到后面的 Key。
 * 当 $retryDeadline > 0 且**本轮尝试过的全部密钥都返回限流码**时，会按 Retry-After /
 * 固定间隔重复尝试，直到成功、超时或出现非限流错误（流式会发 SSE 注释行保活）。
 * 限流码默认仅 429，可由 api_sources.rate_limit_codes 按源自定义（见 common/rate-limit-codes.php）。
 * 429001(tpm/rpm) 不再快速失败：tpm/rpm 按分钟窗口计，等窗口重置即可恢复，
 * 同样走挂起重试，直到 retryDeadline 超时仍 429 才放弃返回。间隔策略：首轮遇 429
 * 快速重试（SOURCE_KEY_RETRY_FIRST_WAIT=5s，新对话体验优先），之后每
 * SOURCE_KEY_RETRY_PROBE_WAIT=10s 探测，优先接上先恢复的 key，整体收敛快。
 */
function try_source_keys(array $source, array $keys, array $body, bool $stream, string $outProtocol, callable $attempt, ?array &$lastFail = null, int $retryDeadline = 0): ?array
{
    // 无密钥时尝试老库回退（不重试）
    if (!$keys) {
        $keyPlain = key_decrypt((string)($source['api_key'] ?? ''));
        if ($keyPlain !== '') {
            $at = $attempt($source, null, $keyPlain, $body);
            if ($at['result']['ok']) {
                return ['result' => $at['result'], 'source' => $source, 'source_key' => null, 'usage' => $at['usage']];
            }
            // 流式：仅 HTTP 2xx 空内容才短路（避免客户端收到两段回复）
            if ($stream && $at['result']['http'] > 0 && $at['result']['http'] < 400) {
                return ['result' => $at['result'], 'source' => $source, 'source_key' => null, 'usage' => $at['usage']];
            }
            $lastFail = $at['result'];
        }
        return null;
    }

    $retryRound = 0; // 429 重试轮次：首轮用 5s 快速重试（首次请求撞上随机密钥 429 时不白等），之后每 10s 探测
    // 反代渠道的「积分闸门」：缓存的剩余积分已知且 <=0 的账号，本轮直接跳过，
    // 不再「随机抽到它、打一次上游、失败一次」浪费一次往返（见 common/relay-credit-gate.php）。
    // 非反代源返回 null，整条逻辑零开销。
    $creditGate = relay_credit_gate_map($source);
    $creditProtocol = strtolower(trim((string)($source['protocol'] ?? '')));
    while (true) {
        // 客户端已断开（如客户端自身超时）：停止挂起，尽早返回，避免白耗 PHP 进程
        if (connection_aborted()) {
            return null;
        }
        $tried   = 0; // 实际发起过请求的密钥数
        $skipCnt = 0; // 因连续失败超限被跳过的密钥数
        $passFail = null; // 本轮失败结果（含 source_key）
        // 本轮每个实际尝试过的密钥返回的 HTTP 状态码。
        // 只用最后一个密钥的结果判断「是否全被限流」会误判（如同源 key1=429、key2=500），
        // 必须收集整轮才能确定「全部密钥都限流」这个挂起前提。
        $roundHttpCodes = [];
        $skipDegraded = 0; // 连续失败降级跳过
        $skipCooling = 0;  // 限流冷却跳过
        $skipNoCredit = 0; // 积分已用完跳过（反代账号）
        $netFail = 0;      // 连续「无 HTTP 响应」次数（超时/连接失败），用于提前跳出整源

        // 随机起始顺序
        // 顺序主备的弊端：总是先打第一个 Key，该 Key 一旦被上游限流，
        // 每次请求都要先浪费一次 429 才切到后面的 Key，且第一个 Key 负载最重最先被打爆。
        // 随机化后每个 Key 被选为先试的概率均等，请求均匀分摊，429 不会集中打在一个 Key 上。
        if (count($keys) > 1) {
            shuffle($keys);
        }

        foreach ($keys as $sk) {
            // 跳过连续失败超限的 Key（自动降级）
            if ((int)($sk['consecutive_fail'] ?? 0) >= SOURCE_KEY_MAX_FAIL) {
                $skipCnt++;
                $skipDegraded++;
                // 记录跳过原因，确保换源时 $lastFail 有值
                if ($passFail === null) {
                    $skNote = trim((string)($sk['note'] ?? ''));
                    $passFail = ['ok' => false, 'http' => 0, 'body' => '', 'error' => "key id={$sk['id']}（{$skNote}）连续失败 {$sk['consecutive_fail']} 次已降级"];
                    $passFail['source_key'] = $sk; // 挂上密钥信息，日志可溯源
                }
                continue;
            }
            // 该 Key 本分钟内已撞过限流：直接跳过，避免拿同一个限流 Key 反复打上游
            if (key_cooldown_active((int)$sk['id'])) {
                $skipCnt++;
                $skipCooling++;
                if ($passFail === null) {
                    $passFail = ['ok' => false, 'http' => 429, 'body' => '', 'error' => '密钥正在限流冷却', 'retry_after' => key_cd_seconds_to_next_minute(), 'key_cooldown' => true];
                    $passFail['source_key'] = $sk;
                }
                continue;
            }
            $keyPlain = key_decrypt((string)$sk['key_value']);
            if ($keyPlain === '') {
                continue;
            }
            // 该账号积分已用完（缓存值）→ 不请求它；等它有积分了再自动回到轮换
            if (relay_credit_gate_blocked($creditGate, $creditProtocol, $keyPlain)) {
                $skipCnt++;
                $skipNoCredit++;
                if ($passFail === null) {
                    $skNote = trim((string)($sk['note'] ?? ''));
                    $passFail = ['ok' => false, 'http' => 0, 'body' => '',
                        'error' => "key id={$sk['id']}（{$skNote}）所属账号积分已用完，已跳过", 'no_credit' => true];
                    $passFail['source_key'] = $sk;
                }
                continue;
            }
            $tried++;
            $at = $attempt($source, $sk, $keyPlain, $body);
            // 上游 400 且错误像「参数不合法」：用清洗后的消息重试一次（去掉 reasoning_content、
            // assistant 的 null content 改空串），兼容会把思考链路原样回传的客户端。
            if (!$at['result']['ok'] && (int)($at['result']['http'] ?? 0) === 400
                && upstream_invalid_param((string)($at['result']['body'] ?? ''))) {
                $cleanBody = sanitize_chat_messages($body);
                if ($cleanBody !== $body) {
                    $retryAt = $attempt($source, $sk, $keyPlain, $cleanBody);
                    if ($retryAt['result']['ok'] || (int)($retryAt['result']['http'] ?? 0) !== 400) {
                        $at = $retryAt; // 清洗后不再是 400：采用清洗结果
                    }
                }
            }
            if ($at['result']['ok']) {
                key_cooldown_clear((int)$sk['id']); // 恢复即解除冷却
                return ['result' => $at['result'], 'source' => $source, 'source_key' => $sk, 'usage' => $at['usage']];
            }
            // 限流码（默认 429，可按源配置）：该 Key 在下一分钟窗口前不再尝试
            if (in_array((int)$at['result']['http'], rate_limit_codes_of($source), true)) {
                key_cooldown_mark((int)$sk['id']);
            }
            // 流式：仅 HTTP 2xx 且**已经向客户端输出过内容**才短路（避免客户端收到两段回复）。
            // no_content=true 表示上游回 2xx 但一个字节都没产出（Trae 用 200 包业务错误码：
            // 4026 上下文超限 / 4008 配额用尽），此时换账号或换源重试是安全的，不能直接判死。
            // 429/5xx 必须继续换 Key。
            if ($stream && $at['result']['http'] > 0 && $at['result']['http'] < 400 && empty($at['result']['no_content'])) {
                return ['result' => $at['result'], 'source' => $source, 'source_key' => $sk, 'usage' => $at['usage']];
            }
            $passFail = $at['result'];
            // 上游明确说积分/额度用完：立刻把该账号缓存成 0，下一次请求直接跳过它，
            // 不必每个请求都去撞一次「余额不足」。
            // 必须同时看 error：流式 200-信封错误（Trae 4008）的 body 是空的，原因写在 error 里，
            // 只查 body 会让这类账号永远不被标记（实测 91 次反复撞同一批已耗尽账号）。
            $creditText = (string)($at['result']['body'] ?? '') . "\n" . (string)($at['result']['error'] ?? '');
            if (relay_upstream_credit_exhausted($creditText)) {
                relay_credit_gate_mark_empty($source, $keyPlain, upstream_fail_hint($creditText));
                $passFail['no_credit'] = true;
            }
            $httpOfKey = (int)$at['result']['http'];
            $roundHttpCodes[] = $httpOfKey;
            $passFail['source_key'] = $sk; // 记录最后一次实际尝试的密钥，全失败时日志可溯源
            // 上游「接了连接但不回数据」/连不上：多半是整条源出问题，不是单 key。
            // 连续 2 个 key 都拿不到任何 HTTP 响应就停止本轮，避免 5 个 key × 60s 干等。
            $netFail = ($httpOfKey === 0) ? $netFail + 1 : 0;
            if ($netFail >= 2) {
                $passFail['error'] = ($passFail['error'] ?? '上游无响应') . '（连续 2 个密钥均无响应，已停止重试本源的其余密钥）';
                break;
            }
        }

        // 本轮没有任何密钥真正发出请求（全部在限流冷却中）：直接返回冷却信息，
        // 不再走「全密钥限流 → 挂起重试」，也避免反复延长源级冷却
        if ($tried === 0 && $skipCnt > 0 && $passFail !== null) {
            $passFail['key_cooldown'] = true;
            $passFail['retry_after'] = key_cd_seconds_to_next_minute();
            // 区分「连续失败临时降级」和「限流冷却」：两者恢复机制不同，混成一句会误导排查
            $why = [];
            if ($skipDegraded > 0) { $why[] = '连续失败已临时降级'; }
            if ($skipCooling > 0) { $why[] = '限流冷却'; }
            if ($skipNoCredit > 0) { $why[] = '账号积分已用完'; }
            // 精确等待：全部 key 都在冷却时，只等「最早恢复」的那个剩余秒数，一次 sleep 即可，
            // 不轮询（轻量）。例：key1 第 1 秒限流、最后 key 第 40 秒限流、窗口 60 秒 → 只等 20 秒。
            if ($skipCooling > 0 && $retryDeadline > 0) {
                $ids = array_map(static fn($k) => (int)$k['id'], $keys);
                $wait = key_cooldown_min_remaining($ids);
                $remaining = $retryDeadline - time();
                if ($wait > 0 && $wait <= $remaining) {
                    if ($stream) {
                        echo ': 全部密钥限流，' . $wait . " 秒后自动重试（等最早恢复的密钥）\n\n";
                        if (ob_get_level() > 0) { ob_flush(); }
                        flush();
                    }
                    sleep($wait);
                    continue; // 重新走一轮：此时最早的 key 已过窗口
                }
            }
            // 全部账号都是「积分用完」：这不是限流，等几十秒也不会恢复，
            // 直接给出可读结论（后台签到/刷新积分拿到正数后会自动恢复轮换）
            if ($skipNoCredit > 0 && $skipCooling === 0 && $skipDegraded === 0) {
                $passFail['error'] = '该渠道账号积分已全部用完，暂不请求（签到或充值拿到积分后自动恢复）';
                $passFail['no_credit'] = true;
            } else {
                $passFail['error'] = '源内密钥均暂不可用（' . implode(' + ', $why) . '），约 '
                    . $passFail['retry_after'] . ' 秒后自动重试';
            }
            $lastFail = $passFail;
            return null;
        }

        // 汇总本轮结果到 $lastFail（供调用方 / 下一阶段使用）
        if ($passFail !== null) {
            $lastFail = $passFail;
            // 全部密钥失败：把「尝试了几个、最后打在哪个 Key」并进错误信息，
            // 让日志（request_logs.error_message）与客户端错误能直接看出限流/封禁打到了哪些密钥
            if ($tried > 0) {
                $w = $lastFail['source_key'] ?? null;
                $note = $w !== null ? trim((string)($w['note'] ?? '')) : '';
                $who  = $w !== null ? "key#{$w['id']}（{$note}）" : '未知';
                $skipTxt = $skipCnt > 0 ? "，{$skipCnt} 个已降级跳过" : '';
                // 把上游错误体里的原因带出来（模型/tools/上下文等），否则用户只看到「HTTP 400」
                $hint = upstream_fail_hint($lastFail['body'] ?? '');
                $detail = $hint !== '' ? '（' . $hint . '）' : '';
                $lastFail['error'] = "源内 {$tried} 个密钥均失败{$skipTxt}，最后尝试 {$who}：" . $lastFail['error'] . $detail;
            }
        }

        // 限流挂起重试：本轮**尝试过的每个密钥都返回限流码**且未超总时长
        // → 等 Retry-After/间隔后重打一轮。限流码由源级 rate_limit_codes 决定（默认仅 429）。
        // tpm/rpm 这类按分钟窗口计的限流，等待后配额窗口重置可能恢复，因此走挂起而非快速失败：
        // 首轮只等 SOURCE_KEY_RETRY_FIRST_WAIT(5s) 快速重打（新对话第一条撞上随机密钥 429 时
        // 体验不受影响，大概率直接命中已恢复的 key），之后每 SOURCE_KEY_RETRY_PROBE_WAIT(10s)
        // 探测一次，优先接上先恢复的 key，整体收敛快；直到 retryDeadline 上限仍限流才放弃。
        // 只要有一个密钥不是限流（如 500/网络错误），说明不是配额问题，立刻快速失败不再干等。
        // 上限/断连保护见下方 remaining 与 connection_aborted()。
        $allRateLimited = $tried > 0
            && count($roundHttpCodes) === $tried
            && array_diff($roundHttpCodes, rate_limit_codes_of($source)) === [];
        if ($allRateLimited && $retryDeadline > 0) {
            $remaining = $retryDeadline - time();
            if ($remaining > 0) {
                $retryRound++;
                // 优先按「最早恢复的 key」精确等待（Redis TTL 直接给剩余秒数）；
                // 拿不到 TTL 时才退回固定 5/10 秒探测。
                $ids = array_map(static fn($k) => (int)$k['id'], $keys);
                $wait = key_cooldown_min_remaining($ids);
                if ($wait < 1) {
                    $wait = (int)($passFail['retry_after'] ?? 0);
                }
                if ($wait < 1) {
                    // 首轮用短间隔快速重试：新对话第一轮就撞上随机密钥 429 时不必白等长间隔；
                    // 之后每 SOURCE_KEY_RETRY_PROBE_WAIT(10s) 探测一次，优先接上先恢复的 key
                    $wait = ($retryRound === 1) ? SOURCE_KEY_RETRY_FIRST_WAIT : SOURCE_KEY_RETRY_PROBE_WAIT;
                }
                $wait = min($wait, $remaining);
                // 流式：发 SSE 注释行让 nginx 不因无数据超时断开
                if ($stream) {
                    echo ': 上游限流 ' . $wait . ' 秒后重试，请稍候' . "\n\n";
                    if (ob_get_level() > 0) { ob_flush(); }
                    flush();
                }
                sleep($wait);
                continue;
            }
        }

        return null;
    }
}
