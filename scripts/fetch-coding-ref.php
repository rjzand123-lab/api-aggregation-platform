<?php
/**
 * 编程能力参考数据自动标注（公开数据源：OpenRouter 官方模型目录）
 *
 * 原理：拉取 OpenRouter /v1/models，优先用目录内 benchmarks 的实测基准
 * （Artificial Analysis 编程指数 coding_index / DesignArena 代码类 ELO）折算 0-100 参考分，
 * 无实测数据时回退解析厂商官方自述词义（打分策略见 scripts/coding-ref-score.php）。
 * 参考分 ≥ coding_ref_threshold（settings 表，默认 65）的模型自动勾选「编程」标签。
 *
 * 可信性说明：
 *   - 只取「公开基准/厂商官方自述」作依据，不猜测、不编造；
 *   - coding_ref_note 记录来源与日期，可审计；
 *   - 人工填写过（coding_manual=1）的模型，脚本只更新信号分数、不覆盖人工值；
 *   - 新加模型无需任何操作：脚本全量扫描启用源，下次调度自动标注。
 *
 * 调度：已内置在 proxy/keepalive.sh（日期标记文件自控每日一次，复用每分钟 cron）。
 * 手动执行：/www/server/php/83/bin/php scripts/fetch-coding-ref.php
 */
declare(strict_types=1);

require dirname(__DIR__) . '/common/bootstrap.php';
require_once __DIR__ . '/coding-ref-score.php';

const OR_MODELS_URL = 'https://openrouter.ai/api/v1/models';
const OR_TIMEOUT    = 30;

/** 拉 OpenRouter 目录，返回 [模型id => ['desc'=>..,'coding_index'=>?int,'code_elo'=>?int]] */
function or_fetch_catalog(): array
{
    $ch = curl_init(OR_MODELS_URL);
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT        => OR_TIMEOUT,
        CURLOPT_CONNECTTIMEOUT => 10,
        CURLOPT_USERAGENT      => 'api-gateway/1.0 (coding-ref-fetcher)',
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
        if (!is_array($m) || !is_string($m['id'] ?? null)) {
            continue;
        }
        // 实测基准：Artificial Analysis 编程指数 + DesignArena 代码类 ELO
        $bench = is_array($m['benchmarks'] ?? null) ? $m['benchmarks'] : [];
        $aa    = is_array($bench['artificial_analysis'] ?? null) ? $bench['artificial_analysis'] : [];
        $ci    = $aa['coding_index'] ?? null;
        $ci    = (is_int($ci) || is_float($ci)) ? (int)round((float)$ci) : null;
        $elo   = null;
        foreach ((array)($bench['design_arena'] ?? []) as $da) {
            if (is_array($da) && ($da['category'] ?? '') === 'codecategories' && isset($da['elo'])) {
                $elo = (int)$da['elo'];
                break;
            }
        }
        $out[strtolower($m['id'])] = [
            'desc'         => (string)($m['description'] ?? ''),
            'coding_index' => $ci,
            'code_elo'     => $elo,
        ];
    }
    return $out;
}

/** 收集待标注模型：全部启用源的 models 列表（源内模型名） */
function collect_models(): array
{
    $pdo = db();
    $rows = $pdo->query('SELECT id, models FROM api_sources WHERE status = 1')->fetchAll(PDO::FETCH_ASSOC);
    $out = [];
    foreach ($rows as $r) {
        $models = json_decode((string)($r['models'] ?? ''), true);
        if (!is_array($models)) {
            continue;
        }
        foreach ($models as $m) {
            $m = (string)$m;
            if ($m === '' || $m === '*') {
                continue;
            }
            $out[] = ['sid' => (int)$r['id'], 'model' => $m];
        }
    }
    return $out;
}

/** 在 OpenRouter 目录里找模型：裸名 → 全名（任意斜杠前缀）→ 反向前缀 */
function or_find_model(string $model, array $catalog): string
{
    $model = strtolower($model);
    if (isset($catalog[$model])) {
        return $model;
    }
    $base = $model;
    if (strpos($base, '/') !== false) {
        $base = substr($base, (int)strrpos($base, '/') + 1);
    }
    foreach (array_keys($catalog) as $orId) {
        $orBase = $orId;
        if (strpos($orBase, '/') !== false) {
            $orBase = substr($orBase, (int)strrpos($orBase, '/') + 1);
        }
        if ($orBase === $base) {
            return $orId;
        }
    }
    return '';
}

/** 读编程勾选阈值（settings，默认 65） */
function coding_ref_threshold(): int
{
    $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
    $stmt->execute(['coding_ref_threshold']);
    $v = (int)$stmt->fetchColumn();
    return ($v >= 10 && $v <= 100) ? $v : 65;
}

$catalog = or_fetch_catalog();
if (!$catalog) {
    fwrite(STDERR, "OpenRouter 目录拉取失败（HTTP 非 2xx 或无 data）\n");
    exit(1);
}

$threshold = coding_ref_threshold();
$targets = collect_models();
$changed = 0;
foreach ($targets as $t) {
    $orId = or_find_model($t['model'], $catalog);
    if ($orId === '') {
        continue; // 目录中没有该模型 → 不动
    }
    $sig = ref_score_combined($catalog[$orId]['desc'], $catalog[$orId]['coding_index'], $catalog[$orId]['code_elo']);
    $score = $sig['score'];
    if ($score <= 0) {
        continue; // 无编程信号 → 不动
    }
    $note = $sig['note'] . '（OpenRouter 官方目录 ' . date('Y-m-d') . '）';

    // 查既有行：人工覆盖过（coding_manual=1）或已有非脚本来源的人工分数 → 只更新信号分，不覆盖人工值
    $stmt = db()->prepare('SELECT coding_ref, coding_ref_note, coding_manual FROM model_meta WHERE source_id = ? AND model_id = ?');
    $stmt->execute([$t['sid'], $t['model']]);
    $row = $stmt->fetch(PDO::FETCH_ASSOC);

    if ($row) {
        $manual = (int)($row['coding_manual'] ?? 0) === 1
            || ($row['coding_ref_note'] !== '' && strpos($row['coding_ref_note'], 'OpenRouter 官方目录') === false);
        if ($manual) {
            // 人工权威分优先：只更新信号分供参考，不覆盖 coding_ref 主值
            db()->prepare(
                'UPDATE model_meta SET coding_ref_note = ?, coding_ref_at = NOW() WHERE source_id = ? AND model_id = ?'
            )->execute([$note, $t['sid'], $t['model']]);
            $changed++;
            continue;
        }
    }

    // 自动标注：参考分 ≥ 阈值 → 自动勾「编程」（coding=1）；否则编程保持 0
    $autoCoding = $score >= $threshold ? 1 : 0;
    db()->prepare(
        'INSERT INTO model_meta (source_id, model_id, coding_ref, coding_ref_note, coding_ref_at, coding)
         VALUES (?, ?, ?, ?, NOW(), ?)
         ON DUPLICATE KEY UPDATE coding_ref = VALUES(coding_ref), coding_ref_note = VALUES(coding_ref_note),
                                 coding_ref_at = NOW(), coding = VALUES(coding)'
    )->execute([$t['sid'], $t['model'], $score, $note, $autoCoding]);
    $changed++;
}

echo "coding-ref 自动标注完成：扫描 " . count($targets) . " 个模型，更新 {$changed} 个（阈值 {$threshold}）\n";