<?php
/**
 * /v1/models 模型列表接口（按密钥类型过滤，含用户自有源）
 *
 * 输出格式统一由后台「模型命名模式」(settings.naming_mode) 决定：
 *   english/english2/chinese → 档位前缀 ID（free/xxx、standard/xxx、免费/xxx …）
 *   family                   → 模型族前缀 ID（deepseek/xxx）
 * 列表里给什么 ID，客户端就用什么 ID 调用（裸名仅作为旧客户端兼容，由 expose_bare_model_ids 控制）。
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/probe.php';
require_once __DIR__ . '/../common/model-meta.php';
require_once __DIR__ . '/../common/model-resolve.php';
require_once __DIR__ . '/models-effort.php';

function _models_aggregate_caps(?int $keyType, ?int $userId): array
{
    $pid = static fn(int $tier, string $m): string => model_id_for_tier($tier, $m);
    $capByModel = [];
    
    foreach (sources_for_user($userId) as $s) {
        if (!source_route_allowed($keyType, $s, $userId)) {
            continue;
        }
        foreach (source_model_capabilities($s) as $mid => $c) {
            $key = $pid((int)$s['tier'], (string)$mid);
            if (!isset($capByModel[$key])) {
                $capByModel[$key] = $c;
            } else {
                foreach ($c as $ck => $cv) {
                    if ($cv) {
                        $capByModel[$key][$ck] = true;
                    }
                }
            }
        }
    }
    
    return [$pid, $capByModel];
}

function _models_build_list(?int $keyType, ?int $userId, callable $pid): array
{
    $list = [];
    $list[] = [
        'id'       => 'auto',
        'object'   => 'model',
        'created'  => time(),
        'owned_by'  => 'api-gateway',
    ];
    
    foreach (sources_for_user($userId) as $s) {
        if (!source_route_allowed($keyType, $s, $userId)) {
            continue;
        }
        $srcModels = json_decode((string)$s['models'], true);
        if (is_array($srcModels)) {
            foreach ($srcModels as $m) {
                if ((string)$m === '*') continue;
                $list[] = [
                    'id'       => $pid((int)$s['tier'], (string)$m),
                    'object'   => 'model',
                    'created'  => time(),
                    'owned_by' => 'api-gateway',
                    '_sid'     => (int)$s['id'],
                    '_mid'     => (string)$m,
                ];
            }
        }
    }
    
    return $list;
}

function _models_dedup_and_attach_caps(array $list, array $capByModel, string $prefer = 'chat'): array
{
    $seen = [];
    $deduped = [];
    // 模型标签（速度/免费/多模态/编程/聊天）：源+模型 → meta，供排序与附加输出
    $metaAll = model_meta_all();
    // 思考档位：把各源声明的原生档位归一成客户端档位后取并集（逻辑见 models-effort.php）
    $effortUnion = _models_effort_union($list, $metaAll);
    
    foreach ($list as $item) {
        $mid = $item['id'];
        if (isset($seen[$mid])) {
            continue;
        }
        $seen[$mid] = true;
        if ($mid !== 'auto') {
            if (isset($capByModel[$mid])) {
                $item['capabilities'] = $capByModel[$mid];
            }
            // 附加模型标签：meta 表优先，未标注时以 capabilities.vision 兜底
            $meta = $metaAll[$item['_sid']][$item['_mid']] ?? null;
            if ($meta) {
                $item['labels'] = [
                    'speed_ms' => $meta['speed_ms'],
                    'is_free'  => $meta['is_free'] === 1,
                    'vision'   => $meta['vision'] === 1,
                    'coding'   => $meta['coding'] === 1,
                    'chat'     => $meta['chat'] === 1,
                    // 编程参考分（公开基准数据，脚本自动打分/人工权威分）：0-100 数值
                    'coding_ref'      => $meta['coding_ref'] > 0 ? $meta['coding_ref'] : null,
                    'coding_ref_note' => $meta['coding_ref_note'] ?: null,
                    'coding_ref_at'   => $meta['coding_ref_at'] ?: null,
                    // 模型能力（质量保障模块 A/D 的配置来源，见 docs/MODEL_QUALITY_GUARD_DESIGN.md 8.4）：
                    // 未知一律输出 null（客户端不要据此推断能力）。
                    'context_window'     => isset($meta['context_window']) && $meta['context_window'] !== null ? (int)$meta['context_window'] : null,
                    'max_output_tokens'  => isset($meta['max_output_tokens']) && $meta['max_output_tokens'] !== null ? (int)$meta['max_output_tokens'] : null,
                ];
                if (!isset($item['capabilities'])) {
                    $item['capabilities'] = [];
                }
                $item['capabilities']['vision'] = ($item['capabilities']['vision'] ?? false) || $meta['vision'] === 1;
            } elseif (isset($item['capabilities']['vision']) && $item['capabilities']['vision']) {
                $item['labels'] = ['speed_ms' => 0, 'is_free' => false, 'vision' => true, 'coding' => false, 'chat' => true, 'coding_ref' => null, 'coding_ref_note' => null, 'coding_ref_at' => null, 'context_window' => null, 'max_output_tokens' => null];
            } else {
                $item['labels'] = ['speed_ms' => 0, 'is_free' => false, 'vision' => false, 'coding' => false, 'chat' => true, 'coding_ref' => null, 'coding_ref_note' => null, 'coding_ref_at' => null, 'context_window' => null, 'max_output_tokens' => null];
            }
            // 思考档位：只在模型确实有声明时输出，未声明不出现该字段
            if (isset($effortUnion[$mid])) {
                if (!isset($item['capabilities'])) {
                    $item['capabilities'] = [];
                }
                $item['capabilities']['reasoning'] = true;
                $item['reasoning_effort_levels'] = $effortUnion[$mid];
            }
            unset($item['_sid'], $item['_mid']);
        }
        $deduped[] = $item;
    }

    return _models_sort_rows($deduped, $prefer);
}

/** 排序：'auto' 恒第一；coding 倾向按参考分降序，其余「免费优先 → 速度快的在前」，同速按 id */
function _models_sort_rows(array $rows, string $prefer = 'chat'): array
{
    usort($rows, static function (array $a, array $b) use ($prefer) {
        if ($a['id'] === 'auto') return -1;
        if ($b['id'] === 'auto') return 1;
        if ($prefer === 'coding') {
            $ar = (int)($a['labels']['coding_ref'] ?? 0);
            $br = (int)($b['labels']['coding_ref'] ?? 0);
            if ($ar !== $br) return $br - $ar;
        } else {
            $af = (int)($a['labels']['is_free'] ?? 0);
            $bf = (int)($b['labels']['is_free'] ?? 0);
            if ($af !== $bf) return $bf - $af;
        }
        $as = (int)($a['labels']['speed_ms'] ?? 0);
        $bs = (int)($b['labels']['speed_ms'] ?? 0);
        if ($as === 0 && $bs === 0) return strcmp((string)$a['id'], (string)$b['id']);
        if ($as === 0) return 1;
        if ($bs === 0) return -1;
        return $as - $bs;
    });
    return $rows;
}

/** 裸名清单：目录可见 ∩ 密钥可达，一模型一行；_source/_tier 为内部字段，不对外 */
function _models_bare_rows(?int $keyType, ?int $userId, string $prefer): array
{
    $list = [['id' => 'auto', 'object' => 'model', 'created' => time(), 'owned_by' => 'api-gateway']];
    foreach (model_visible_models($keyType, $userId, false, true) as $row) {
        unset($row['_source'], $row['_tier']);
        $list[] = $row;
    }
    return _models_sort_rows($list, $prefer);
}

function handle_models_route(?int $keyType, ?int $userId, string $prefer = 'chat'): void
{
    [$pid, $capByModel] = _models_aggregate_caps($keyType, $userId);
    $list = _models_build_list($keyType, $userId, $pid);
    $deduped = _models_dedup_and_attach_caps($list, $capByModel, $prefer);
    
    json_out(['object' => 'list', 'data' => $deduped]);
}
