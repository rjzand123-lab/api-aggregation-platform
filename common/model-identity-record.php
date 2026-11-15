<?php
/**
 * 模块 B：模型身份与渠道稳定性（记录 + 漂移告警）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 6 章。
 *
 * 一个必须说清的事实（6.5 节）：无状态 API 下 conversation_id 只负责关联请求，
 * 不代表服务端持有上下文；而且实测客户端几乎不提供会话标识（2958 条请求里
 * user 字段 0 条、session 18 条）。所以本模块**不做会话级亲和**，只做两件事：
 *   1. 记录身份四元组：public_model → source_id → upstream_model → account_id
 *      （account_id 只在日志里出现，绝不记录密钥明文）；
 *   2. 同一 client_key_id + public_model 在短时间内换了 source 时记一条告警。
 *
 * 为什么不做会话亲和（6.5）：缓存并未因账号轮换失效（实测命中 97%+），
 * 而会话亲和会让长对话集中于单账号（实测最长 671 次请求），收益不明确、风险明确。
 *
 * 性能红线（10.1）：身份记录是纯内存赋值；漂移检测走 Redis（一条命令，失败即跳过），
 * 不查 DB。Redis 不可用时只是「检测不到漂移」，不影响请求。
 *
 * 关联：v1/index.php（调用点）、common/quality-record.php（落库）、
 *       common/redis.php（缓存）、common/model-capability.php（同族读取）。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-config.php';
require_once __DIR__ . '/quality-record.php';
require_once __DIR__ . '/redis.php';

/** 漂移检测窗口（秒）：同一密钥+模型在此时长内换源才算「短时间漂移」 */
const MODEL_IDENTITY_WINDOW = 600;

/**
 * 记录本次请求的模型身份，并在检测到短时间换源时记录告警。
 *
 * @param array  $body          客户端原始请求体（取 public model）
 * @param array  $client        客户端密钥行（取 id）
 * @param array  $source        实际使用的源
 * @param string $model         源内模型名（归一后）
 * @param string $upstreamModel model_map 映射后真正发给上游的名字
 */
function model_identity_record(array $body, array $client, array $source, string $model, string $upstreamModel): void
{
    if (!quality_log_enabled()) {
        return;
    }
    // model 列已存「源内模型名」，这里补上游真实名（G3：日志里能回查实际打的是哪个模型）
    if ($upstreamModel !== '') {
        quality_record(['upstream_model' => mb_substr($upstreamModel, 0, 100, 'UTF-8')]);
    }
    $sourceId = (int)($source['id'] ?? 0);
    $keyId = (int)($client['id'] ?? 0);
    if ($sourceId <= 0) {
        return;
    }
    $publicModel = trim((string)($body['model'] ?? ''));
    if ($publicModel === '') {
        $publicModel = $model;
    }
    $prevSource = model_identity_remember($keyId, $publicModel, $sourceId);
    // 只有「之前记录过且不是同一个源」才算漂移；首次请求不告警（否则每条请求都会误报）
    if ($prevSource === null || $prevSource === $sourceId) {
        return;
    }
    model_identity_record_change('source_drift', $prevSource, $sourceId);
    error_log(sprintf(
        '[model-identity] 短时间换源：key#%d 模型 %s 由源 %d 漂移到源 %d',
        $keyId, $publicModel, $prevSource, $sourceId
    ));
}

/**
 * 读写「上次这个密钥+模型走的源」，返回上一次的 source_id（无记录返回 null）。
 * Redis 不可用时返回 null（等价「无法判断漂移」，不报错、不阻塞）。
 */
function model_identity_remember(int $clientKeyId, string $publicModel, int $sourceId): ?int
{
    $r = redis();
    if (!$r) {
        return null;
    }
    $ck = 'midn:' . $clientKeyId . ':' . substr(hash('sha256', $publicModel), 0, 16);
    try {
        $prev = $r->get($ck);
        // 只在「目标源变化」时写：请求量下避免每请求一次写（设计 12.2「不为每请求写 Redis」的精神）。
        // 未变化时不续期，窗口自然到期；到期后首次请求重新建立基线。
        if ($prev === false || $prev === null || $prev === '' || (int)$prev !== $sourceId) {
            $r->setex($ck, MODEL_IDENTITY_WINDOW, (string)$sourceId);
        }
        return ($prev === false || $prev === null || $prev === '') ? null : (int)$prev;
    } catch (Throwable $e) {
        return null; // 缓存异常只丢检测能力，绝不影响请求
    }
}

/**
 * 记录「模型身份被改变」及其原因（6.3 最后一行、6.4 第 4 步）。
 *
 * @param string $reason 原因标签：auto_mode_model_switch / source_drift / failover_model_switch
 * @param int    $from   原 source_id（0=未知）
 * @param int    $to     新 source_id（0=未知）
 */
function model_identity_record_change(string $reason, int $from = 0, int $to = 0): void
{
    quality_record([
        'model_identity_changed' => 1,
        'identity_change_reason' => mb_substr($reason, 0, 64, 'UTF-8'),
    ]);
}

/**
 * 是否允许「为了成功率而换模型」（6.4 第 4 步）。
 *
 * 现状：只有 autoMode（客户端没指定模型）允许同源换模型；用户显式指定模型时
 * failover_try_source 传 allowModelSwitch=false，绝不会偷换。
 * 打开 model_identity_guard 后本函数收紧语义：非 autoMode 一律不允许——
 * 即「未验证兼容的模型不得自动替换」，把现状写成显式规则并留痕。
 *
 * @param bool $autoMode 是否 auto 选模型
 * @return bool 是否允许换模型
 */
function model_identity_may_switch(bool $autoMode): bool
{
    if (!$autoMode) {
        return false;
    }
    // autoMode 下允许（现状行为），但要求记录原因（调用方在 resp['switched'] 时记录）
    return true;
}