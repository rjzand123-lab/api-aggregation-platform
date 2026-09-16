<?php
/**
 * /v1/models 模型列表接口（按密钥类型过滤，含用户自有源）
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/probe.php';

function _models_aggregate_caps(?int $keyType, ?int $userId): array
{
    $pid = static fn(int $tier, string $m): string => tier_model_prefix($tier) . '/' . $m;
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
                ];
            }
        }
    }
    
    return $list;
}

function _models_dedup_and_attach_caps(array $list, array $capByModel): array
{
    $seen = [];
    $deduped = [];
    
    foreach ($list as $item) {
        $mid = $item['id'];
        if (isset($seen[$mid])) {
            continue;
        }
        $seen[$mid] = true;
        if ($mid !== 'auto' && isset($capByModel[$mid])) {
            $item['capabilities'] = $capByModel[$mid];
        }
        $deduped[] = $item;
    }
    
    return $deduped;
}

function handle_models_route(?int $keyType, ?int $userId): void
{
    [$pid, $capByModel] = _models_aggregate_caps($keyType, $userId);
    $list = _models_build_list($keyType, $userId, $pid);
    $deduped = _models_dedup_and_attach_caps($list, $capByModel);
    
    json_out(['object' => 'list', 'data' => $deduped]);
}
