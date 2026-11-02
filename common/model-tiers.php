<?php
/**
 * 模型档位前缀体系（命名模式可切换，settings.naming_mode 全局控制）
 * 命名模式：
 *   english  = free/mid/high/paid（默认，原版）
 *   english2 = free/standard/premium/paid（英文直白）
 *   chinese  = 免费/中等/高级/付费（中文档位）
 *   family   = 模型族名前缀（deepseek/xxx、glm/xxx），档位由密钥类型隐含 + 源推导
 * 解析兼容：所有模式都识别全部档位词（新旧英文+中文），旧客户端平滑迁移；
 * 生成（/v1/models 输出、提示文案）只按当前模式。
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';

const NAMING_MODES = ['english', 'english2', 'chinese', 'family'];

/** 当前命名模式（settings.naming_mode，缺省 english） */
function naming_mode(): string
{
    $m = setting_get('naming_mode', 'english');
    return in_array($m, NAMING_MODES, true) ? $m : 'english';
}

/** 档位词全表（解析用：所有模式都识别，旧客户端带 free/mid/high/paid 也能继续调） */
function model_tier_words(): array
{
    return [
        'free'     => 0,
        'mid'      => 1,
        'high'     => 2,
        'paid'     => 3,
        'standard' => 1,
        'premium'  => 2,
        '免费'     => 0,
        '中等'     => 1,
        '高级'     => 2,
        '付费'     => 3,
    ];
}

/** 按当前模式的档位前缀表（生成用：/v1/models 输出与报错提示；family 用中文做文案） */
function model_tier_prefixes(): array
{
    return match (naming_mode()) {
        'english2' => ['free' => 0, 'standard' => 1, 'premium' => 2, 'paid' => 3],
        'chinese', 'family' => ['免费' => 0, '中等' => 1, '高级' => 2, '付费' => 3],
        default    => ['free' => 0, 'mid' => 1, 'high' => 2, 'paid' => 3],
    };
}

/** 档位 → 当前模式前缀（family 模式返回中文档位词，用于人读文案） */
function tier_model_prefix(int $tier): string
{
    foreach (model_tier_prefixes() as $p => $t) {
        if ($t === $tier) {
            return (string)$p;
        }
    }
    return 'free';
}

/**
 * 拆解模型请求名 → [裸模型名, 档位|null]
 * - 前缀是档位词（任意模式都识别）→ 剥前缀并返回档位
 * - family 模式：非档位词前缀视为族名前缀，一并剥掉（档位由上层 resolve 推导）
 * - 档位模式：非档位词前缀不剥（原样返回，由上层按裸名拒绝）
 */
function split_model_prefix(string $model): array
{
    $slash = strpos($model, '/');
    if ($slash === false) {
        return [$model, null];
    }
    $p = strtolower(substr($model, 0, $slash));
    $words = model_tier_words();
    if (isset($words[$p])) {
        return [substr($model, $slash + 1), $words[$p]];
    }
    if (naming_mode() === 'family') {
        return [substr($model, $slash + 1), null];
    }
    return [$model, null];
}

/** 模型族前缀：deepseek-v4-flash → deepseek；z-ai/glm-5.3-flash → glm；gpt-oss-120b → gpt */
function family_prefix_for_model(string $mid): string
{
    $base = $mid;
    $slash = strrpos($mid, '/');
    if ($slash !== false) {
        $base = substr($mid, $slash + 1);
    }
    $seg = explode('-', $base, 2)[0];
    $seg = strtolower($seg);
    if (strlen($seg) < 2 || preg_match('/^\d/', $seg) === 1) {
        $seg = strtolower($base);
    }
    return $seg;
}

/**
 * 生成模型对外完整 ID（/v1/models 与用户端模型列表统一走这里）：
 * family 模式=模型族前缀（deepseek/deepseek-v4-flash），其余=当前模式档位前缀（free/deepseek-v4-flash）。
 */
function model_id_for_tier(int $tier, string $mid): string
{
    return naming_mode() === 'family'
        ? family_prefix_for_model($mid) . '/' . $mid
        : tier_model_prefix($tier) . '/' . $mid;
}
