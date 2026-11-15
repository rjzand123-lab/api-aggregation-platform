<?php
/**
 * 上下文窗口 / 最大输出 token 自动标注（公开数据源：OpenRouter 官方模型目录）
 *
 * 为什么需要：模块 A（上下文质量管理）要靠 model_meta.context_window 才能算预算，
 * 而「未知窗口」一律走透明模式（不裁剪）。不填窗口，裁剪功能等于没启用。
 *
 * 数据可信性（与 scripts/fetch-coding-ref.php 同一套原则）：
 *   - 只取 OpenRouter 官方目录的 context_length / top_provider.max_completion_tokens，
 *     不推断、不编造；
 *   - 匹配规则严格且可解释（见 match_model()），**任何一个环节不唯一就不写**，
 *     宁可留 NULL（= 透明模式，安全）也不猜；
 *   - 只填「当前为 NULL」的行：管理员在后台手工填过的值永远优先，脚本不覆盖；
 *   - 同时把值写进 model_catalog.context_len（全局目录视图），两处口径一致。
 *
 * 调度：手动执行即可（窗口变化很慢），也可放进 keepalive.sh 每日一次：
 *   /www/server/php/83/bin/php scripts/fetch-context-window.php [--dry-run]
 *
 * 关联：common/context-budget.php（消费方）、common/migrate-quality.php（建列）、
 *       common/model-capability.php（读取）、scripts/fetch-coding-ref.php（同源脚本）。
 */
declare(strict_types=1);

require dirname(__DIR__) . '/common/bootstrap.php';

const CW_OR_URL = 'https://openrouter.ai/api/v1/models';
const CW_TIMEOUT = 30;

/** 拉 OpenRouter 目录：id => ['ctx'=>int,'maxout'=>int] */
function cw_fetch_catalog(): array
{
    $ch = curl_init(CW_OR_URL);
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT        => CW_TIMEOUT,
        CURLOPT_CONNECTTIMEOUT => 10,
        CURLOPT_USERAGENT      => 'api-gateway/1.0 (context-window-fetcher)',
    ]);
    $body = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = curl_error($ch);
    curl_close($ch);
    if ($err !== '' || $http < 200 || $http >= 300) {
        return [];
    }
    $j = json_decode((string)$body, true);
    if (!is_array($j) || !is_array($j['data'] ?? null)) {
        return [];
    }
    $out = [];
    foreach ($j['data'] as $m) {
        $id = strtolower((string)($m['id'] ?? ''));
        if ($id === '') {
            continue;
        }
        $out[$id] = [
            'ctx'    => (int)($m['context_length'] ?? 0),
            'maxout' => (int)($m['top_provider']['max_completion_tokens'] ?? 0),
        ];
    }
    return $out;
}

/** 取最后一段（去组织前缀）：deepseek-ai/DeepSeek-V4.1-Flash → deepseek-v4.1-flash */
function cw_base(string $s): string
{
    $p = strrpos($s, '/');
    return strtolower($p === false ? $s : substr($s, $p + 1));
}

/** 家族键：抹掉版本号与日期/事件后缀，只留「厂商-产品-档位」主干，用于同族收敛 */
function cw_family(string $s): string
{
    $s = cw_base($s);
    $s = str_replace(['_', '.'], '-', $s);
    $s = (string)preg_replace('/-v\d+(-\d+)?/', '-', $s);          // -v4 / -v4-1
    $s = (string)preg_replace('/-\d{3,4}(-[a-z]+)*$/', '', $s);     // -0731 / -1017
    $s = (string)preg_replace('/-(event|batch|sg|exp|preview|free)$/', '', $s);
    $s = (string)preg_replace('/-+/', '-', $s);
    return trim($s, '-');
}

/**
 * 在目录里定位模型候选。
 *
 * 四级匹配，逐级收紧：
 *   1. 全名精确           → 唯一，确定
 *   2. 去前缀后精确       → 唯一，确定
 *   3. 去前缀后同一 base  → 唯一才算确定
 *   4. 同家族（cw_family）→ 返回全部候选，由 cw_agree() 逐字段判断：
 *      同族多种写法本来可能是同一产品（DeepSeek Flash 有 4~5 种写法），
 *      **只要所有候选在该字段上取值一致就可采信**；不一致说明可能是不同产品，该字段留空。
 *
 * @return array{ids:string[], how:string}
 */
function cw_match(string $model, array $catalog): array
{
    $m = strtolower($model);
    $base = cw_base($m);
    if (isset($catalog[$m])) {
        return [['ids' => [$m], 'how' => 'exact']];
    }
    if (isset($catalog[$base])) {
        return [['ids' => [$base], 'how' => 'base']];
    }
    $baseHits = [];
    foreach ($catalog as $id => $v) {
        if (cw_base((string)$id) === $base) {
            $baseHits[] = (string)$id;
        }
    }
    if (count($baseHits) === 1) {
        return [['ids' => $baseHits, 'how' => 'base-unique']];
    }
    $fam = [];
    $fk = cw_family($model);
    foreach ($catalog as $id => $v) {
        if (cw_family((string)$id) === $fk) {
            $fam[] = (string)$id;
        }
    }
    if (count($fam) > 0) {
        return [['ids' => $fam, 'how' => 'family' . (count($fam) > 1 ? '-agree' : '-unique')]];
    }
    return [['ids' => [], 'how' => 'none']];
}

/**
 * 候选集合在某字段上是否一致；一致返回该值，否则 null（宁可留空也不猜）。
 * @param string[] $ids 候选目录 id
 * @param string   $field ctx|maxout
 */
function cw_agree(array $ids, array $catalog, string $field): ?int
{
    if ($ids === []) {
        return null;
    }
    $vals = [];
    foreach ($ids as $id) {
        $v = (int)($catalog[$id][$field] ?? 0);
        if ($v <= 0) {
            return null; // 有候选缺该字段 → 该字段不确定
        }
        $vals[$v] = true;
    }
    return count($vals) === 1 ? (int)array_key_first($vals) : null;
}

/** 待填清单：全部启用源的模型（源内写法） */
function cw_targets(): array
{
    $out = [];
    foreach (db()->query('SELECT id, models FROM api_sources WHERE status = 1 ORDER BY id') as $r) {
        foreach ((array)json_decode((string)$r['models'], true) as $m) {
            $m = (string)$m;
            if ($m === '' || $m === '*') {
                continue;
            }
            $out[] = ['sid' => (int)$r['id'], 'model' => $m];
        }
    }
    return $out;
}

$dryRun = in_array('--dry-run', $argv, true);
$catalog = cw_fetch_catalog();
if (!$catalog) {
    fwrite(STDERR, "OpenRouter 目录拉取失败（HTTP 非 2xx 或无 data），本次不做任何修改\n");
    exit(1);
}
echo 'OpenRouter 目录：', count($catalog), " 个模型\n";
if ($dryRun) {
    echo "（--dry-run：只打印计划，不写库）\n";
}

$filled = 0;
$skippedManual = 0;
$unmatched = [];
foreach (cw_targets() as $t) {
    [$hit] = cw_match($t['model'], $catalog);
    $ids = $hit['ids'];
    $how = $hit['how'];
    if ($ids === []) {
        $unmatched[$how][] = '源' . $t['sid'] . ' ' . $t['model'];
        continue;
    }
    // 逐字段判断：上下文窗口与最大输出各自独立（DeepSeek Flash 家族就是 ctx 一致、maxout 不一致）
    $ctx = cw_agree($ids, $catalog, 'ctx');
    $maxout = cw_agree($ids, $catalog, 'maxout');
    if ($ctx === null) {
        $unmatched['ctx-inconsistent'][] = '源' . $t['sid'] . ' ' . $t['model'] . '（候选：' . implode('|', $ids) . '）';
        continue;
    }
    $stmt = db()->prepare('SELECT context_window, max_output_tokens FROM model_meta WHERE source_id = ? AND model_id = ?');
    $stmt->execute([$t['sid'], $t['model']]);
    $row = $stmt->fetch(PDO::FETCH_ASSOC);
    // 已有值（管理员手工填过）→ 不覆盖；只有 NULL 才填
    $needCtx = ($row === false) || $row['context_window'] === null || (int)$row['context_window'] <= 0;
    // 行不存在（新建）时两个字段都要写；行存在时只在 NULL 上补，已填过的一律不动
    $needOut = $maxout !== null && ($row === false || $row['max_output_tokens'] === null);
    if (!$needCtx) {
        $skippedManual++;
        continue;
    }
    printf("源%-3d %-42s → %-46s ctx=%-8d maxout=%-8s (%s)\n",
        $t['sid'], $t['model'], (string)$ids[0] . (count($ids) > 1 ? '…' : ''), $ctx,
        $needOut ? (string)$maxout : '保留', $how);
    $filled++;
    if ($dryRun) {
        continue;
    }
    if ($row !== false) {
        if ($needOut) {
            db()->prepare('UPDATE model_meta SET context_window = ?, max_output_tokens = ? WHERE source_id = ? AND model_id = ?')
                ->execute([$ctx, $maxout, $t['sid'], $t['model']]);
        } else {
            db()->prepare('UPDATE model_meta SET context_window = ? WHERE source_id = ? AND model_id = ?')
                ->execute([$ctx, $t['sid'], $t['model']]);
        }
    } else {
        db()->prepare('INSERT INTO model_meta (source_id, model_id, context_window, max_output_tokens) VALUES (?, ?, ?, ?)')
            ->execute([$t['sid'], $t['model'], $ctx, $maxout]);
    }
    // 全局目录视图同口径（model_catalog 按裸模型名，不区分源；已有值不动）
    if (db_has_table('model_catalog')) {
        $cat = db()->prepare('SELECT id, context_len FROM model_catalog WHERE model_name = ?');
        $cat->execute([$t['model']]);
        $cl = $cat->fetch(PDO::FETCH_ASSOC);
        if ($cl !== false && (int)$cl['context_len'] === 0) {
            db()->prepare('UPDATE model_catalog SET context_len = ? WHERE id = ?')->execute([$ctx, (int)$cl['id']]);
        }
    }
}

echo "\n本次写入 {$filled} 行；已有值跳过 {$skippedManual} 行\n";
foreach ($unmatched as $reason => $list) {
    echo '未写入（' . $reason . '）：' . implode('、', $list) . "\n";
}
if ($filled > 0 && !$dryRun) {
    cache_clear('sources'); // 让 /v1/models 等读缓存的地方立刻看到新能力
}
echo $dryRun ? "dry-run 结束（未改库）\n" : "完成\n";