<?php
/**
 * thinking 参数注入策略（源级 / 模型级开关）
 *
 * 背景（2026-11-11 实测）：网关的「DeepSeek 优化」（client_keys.ds_opt）会对
 * 名字以 deepseek 开头的模型无条件注入 `thinking:{"type":"enabled"}`。这个字段是
 * Anthropic 风格的，官方 DeepSeek / 日日新那类上游能接受（或忽略），但 **AMD 这类
 * 严格校验的 OpenAI 兼容网关会直接 400**：
 *   {"param":"thinking","code":"unsupported_parameter",
 *    "message":"\"thinking\" is not supported on /v1/chat/completions ... use reasoning_effort"}
 *
 * 所以把「发不发 thinking」做成两级开关，而不是写死规则：
 *   - 源级 api_sources.thinking_mode：0=自动（沿用旧规则：模型名 deepseek 开头才注入）
 *     / 1=总是注入 / 2=从不注入
 *   - 模型级 model_meta.thinking_mode：0=跟随源 / 1=注入 / 2=不注入（优先级更高）
 *
 * 关联：v1/request-prep.php（调用方）、common/model-meta.php（模型级读写）、
 *       api/admin-routes/source-manage.php（保存源级开关）。
 */
declare(strict_types=1);

/** 模式常量：0 自动/跟随，1 总是注入，2 从不注入 */
const THINKING_MODE_AUTO = 0;
const THINKING_MODE_ON = 1;
const THINKING_MODE_OFF = 2;

/** 归一化外部输入（表单/接口可能传 "1"/1/true），非法值回落自动 */
function thinking_mode_norm(mixed $v): int
{
    $n = is_bool($v) ? ($v ? 1 : 0) : (int)($v ?? 0);
    return in_array($n, [THINKING_MODE_AUTO, THINKING_MODE_ON, THINKING_MODE_OFF], true) ? $n : THINKING_MODE_AUTO;
}

/**
 * 是否给这次请求注入 thinking 参数。
 *
 * @param int  $modelMode  模型级模式（0 跟随源）
 * @param int  $sourceMode 源级模式（0 自动）
 * @param bool $deepseekName 模型名是否以 deepseek 开头（旧规则依据）
 */
function thinking_mode_inject(int $modelMode, int $sourceMode, bool $deepseekName): bool
{
    $modelMode = thinking_mode_norm($modelMode);
    if ($modelMode === THINKING_MODE_ON) {
        return true;
    }
    if ($modelMode === THINKING_MODE_OFF) {
        return false;
    }
    $sourceMode = thinking_mode_norm($sourceMode);
    if ($sourceMode === THINKING_MODE_ON) {
        return true;
    }
    if ($sourceMode === THINKING_MODE_OFF) {
        return false;
    }
    return $deepseekName;
}

/**
 * 模型级模式（model_meta.thinking_mode）：0=跟随源。
 * 列未迁移/查询失败时返回 0（走源级与自动规则），绝不让开关失效于异常。
 */
function thinking_mode_model(int $sourceId, string $modelId): int
{
    if ($sourceId <= 0 || $modelId === '') {
        return THINKING_MODE_AUTO;
    }
    static $cache = [];
    $ck = $sourceId . '|' . $modelId;
    if (array_key_exists($ck, $cache)) {
        return $cache[$ck];
    }
    try {
        $stmt = db()->prepare('SELECT thinking_mode FROM model_meta WHERE source_id = ? AND model_id = ? LIMIT 1');
        $stmt->execute([$sourceId, $modelId]);
        $v = $stmt->fetchColumn();
        $cache[$ck] = $v === false ? THINKING_MODE_AUTO : thinking_mode_norm($v);
    } catch (Throwable $e) {
        $cache[$ck] = THINKING_MODE_AUTO;
    }
    return $cache[$ck];
}

/** 模式的中文说明（后台展示/错误文案共用） */
function thinking_mode_label(int $mode): string
{
    return match (thinking_mode_norm($mode)) {
        THINKING_MODE_ON => '总是注入 thinking',
        THINKING_MODE_OFF => '从不注入 thinking',
        default => '自动（deepseek 名才注入）',
    };
}

/**
 * 本次请求最终生效的 thinking 模式（模型级优先 → 源级 → 自动）。
 *
 * 抽出来是为了让「真正决定注入策略的地方」（v1/request-prep.php）与
 * 「只做记录的地方」（common/param-profile.php 的参数档案）用的是同一份判定，
 * 否则档案里写的模式与实际发出去的行为可能不一致。
 */
function thinking_mode_effective(array $source, string $model): int
{
    $modelMode = thinking_mode_model((int)($source['id'] ?? 0), $model);
    return $modelMode !== THINKING_MODE_AUTO
        ? $modelMode
        : thinking_mode_norm($source['thinking_mode'] ?? THINKING_MODE_AUTO);
}