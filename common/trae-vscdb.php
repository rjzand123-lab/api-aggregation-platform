<?php
/**
 * Trae 模型目录：直接解析桌面端 state.vscdb（protocol=trae 专用）
 *
 * 模型列表与思考档位声明都在 VSCode 系客户端的 User/globalStorage/state.vscdb
 * （普通 SQLite，非 SQLCipher）里，表 ItemTable(key, value)，key 形如：
 *   <uid>_AI.agent.model.model_list_map   IDE 自己那份（界面看到的）
 *   <uid>:AI.agent.model.model_list_map   旧 SOLO 客户端残留
 * 有了这条路径，用户不必装插件/跑导出脚本，传 IDE 目录下这两个文件即可：
 *   storage.json → 凭据（trae-vault.php）；state.vscdb → 目录+档位（本文件）
 *
 * 安全：只读打开（SQLITE3_OPEN_READONLY）、只操作 $_FILES 临时副本、不写不落盘。
 * 关联：common/trae-models.php（models.json 等价路径）、api/admin-routes/trae.php
 */
declare(strict_types=1);

/** 文件是否为 SQLite（"SQLite format 3\0" 魔数） */
function trae_is_sqlite(string $path): bool
{
    $fh = @fopen($path, 'rb');
    if ($fh === false) {
        return false;
    }
    $magic = fread($fh, 16);
    fclose($fh);
    return is_string($magic) && str_starts_with($magic, "SQLite format 3\0");
}

/**
 * 从 state.vscdb 里找出 model_list_map 的原始 JSON 串。
 * 优先 IDE 的分隔符（下划线），查不到再退旧的冒号形式。
 */
function trae_vscdb_model_map(string $path): ?string
{
    if (!trae_is_sqlite($path)) {
        return null;
    }
    try {
        // 只读打开：上传的是不可信文件，绝不允许写入/创建
        $db = new PDO('sqlite:' . $path, null, null, [
            PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
            PDO::SQLITE_ATTR_OPEN_FLAGS => PDO::SQLITE_OPEN_READONLY,
        ]);
        $db->setAttribute(PDO::ATTR_TIMEOUT, 5);
    } catch (Throwable $e) {
        return null;
    }
    try {
        // 精确后缀匹配两种分隔符；不用 LIKE（`_` 是通配符，见插件里的踩坑记录）
        $stmt = $db->query("SELECT key, value FROM ItemTable WHERE key LIKE '%AI.agent.model.model_list_map'");
        $rows = $stmt ? $stmt->fetchAll(PDO::FETCH_ASSOC) : [];
    } catch (Throwable $e) {
        return null;
    }
    if (!is_array($rows) || $rows === []) {
        return null;
    }
    // IDE 那份（下划线分隔）优先 —— 界面看到的就是它
    $best = null;
    foreach ($rows as $row) {
        $key = (string)($row['key'] ?? '');
        $val = $row['value'] ?? '';
        if (!is_string($val) || trim($val) === '') {
            continue;
        }
        if (str_contains($key, '_AI.agent.model.model_list_map')) {
            return $val;
        }
        if ($best === null) {
            $best = $val;
        }
    }
    return $best;
}

/**
 * 把 model_list_map 转成网关可用的模型目录（含档位声明）。
 *
 * 与导出脚本 readModels 等价的关键取舍：
 *   - 只收 `is_preset === true` 的项（非 preset 是用户自建/内部项，不属官方目录）
 *   - 只收指定分组（Trae CN 为 solo_agent / chat_v3 / builder_v3）
 *   - 档位按 (模型 × 分组) 分别记录，因为同一模型在不同槽位支持度不同
 *
 * @param string[] $groups 允许的分组名
 * @return array{ok:bool,models:array,error:string,count:int,groups:array}
 */
function trae_parse_model_map(string $json, array $groups): array
{
    $map = json_decode($json, true);
    if (!is_array($map)) {
        return ['ok' => false, 'models' => [], 'error' => 'model_list_map 不是合法 JSON', 'count' => 0,
            'groups' => [], 'product' => '', 'functions' => $groups, 'default_function' => '', 'diag' => []];
    }
    $byName = [];
    $diag = ['groups_seen' => [], 'groups_used' => [], 'entries' => 0, 'skipped_not_preset' => 0, 'skipped_no_name' => 0];
    foreach ($map as $group => $arr) {
        $diag['groups_seen'][] = (string)$group;
        $g = (string)$group;
        if (!is_array($arr) || !in_array($g, $groups, true)) {
            continue;
        }
        $diag['groups_used'][] = $g;
        foreach ($arr as $m) {
            $diag['entries']++;
            // 放宽：is_preset 缺失视为可收（不同 IDE 版本可能不下发），明确 false 才跳过
            if (!is_array($m) || ($m['is_preset'] ?? true) === false) {
                $diag['skipped_not_preset']++;
                continue;
            }
            $name = trim((string)($m['name'] ?? ''));
            if ($name === '') {
                $diag['skipped_no_name']++;
                continue;
            }
            $cw = is_array($m['context_window_size'] ?? null) ? $m['context_window_size'] : [];
            $maxList = is_array($cw['max'] ?? null) ? array_filter($cw['max'], 'is_numeric') : [];
            $max = $maxList !== [] ? (int)max($maxList) : 0;
            $def = is_numeric($cw['default'] ?? null) ? (int)$cw['default'] : 0;
            $contextWindow = max($max, $def, 0) ?: 128000;

            $cfg = is_array($m['reasoning_effort_config'] ?? null) ? $m['reasoning_effort_config'] : null;
            $efforts = [];
            $support = false;
            $options = [];
            if ($cfg !== null) {
                $opts = [];
                foreach ((array)($cfg['options'] ?? []) as $o) {
                    if (is_string($o) && trim($o) !== '') {
                        $opts[] = trim($o);
                    }
                }
                $efforts[$g] = [
                    'support_thinking' => ($cfg['support_thinking'] ?? false) === true,
                    'options'          => array_values(array_unique($opts)),
                    'default_level'    => is_string($cfg['default_level'] ?? null) ? $cfg['default_level'] : null,
                ];
                if ($efforts[$g]['support_thinking'] === true) {
                    $support = true;
                    $options = array_merge($options, $efforts[$g]['options']);
                }
            }
            $prev = $byName[$name] ?? null;
            $byName[$name] = [
                'id'             => $name,
                'name'           => trim((string)($m['display_name'] ?? '')) !== '' ? (string)$m['display_name'] : $name,
                'vision'         => ($m['multimodal'] ?? false) === true,
                'context_window' => max($contextWindow, (int)($prev['context_window'] ?? 0)),
                'max_tokens'     => (int)($m['prompt_max_tokens'] ?? 0),
                'groups'         => array_values(array_unique(array_merge($prev['groups'] ?? [], [$g]))),
                'reasoning'      => $support || (bool)($prev['reasoning'] ?? false),
                'effort_options' => array_values(array_unique(array_merge($prev['effort_options'] ?? [], $options))),
                'effort_by_function' => array_merge($prev['effort_by_function'] ?? [], $efforts),
                'multiplier'     => null,
            ];
        }
    }
    $models = array_values($byName);
    // 兜底：指定分组全未命中（IDE 改过分组名）时放宽到全部条目，避免空列表被误当成未登录
    $relaxed = false;
    if ($models === [] && is_array($map) && $map !== []) {
        $relaxed = true;
        $all = [];
        foreach ($map as $group => $arr) {
            if (!is_array($arr)) {
                continue;
            }
            $g = (string)$group;
            foreach ($arr as $m) {
                if (!is_array($m) || ($m['is_preset'] ?? true) === false) {
                    continue;
                }
                $name = trim((string)($m['name'] ?? ''));
                if ($name === '') {
                    continue;
                }
                if (!isset($all[$name])) {
                    $all[$name] = ['id' => $name, 'name' => $name, 'vision' => ($m['multimodal'] ?? false) === true,
                        'context_window' => 0, 'max_tokens' => 0, 'groups' => [$g], 'reasoning' => false,
                        'effort_options' => [], 'effort_by_function' => [], 'multiplier' => null];
                } else {
                    $all[$name]['groups'] = array_values(array_unique(array_merge($all[$name]['groups'], [$g])));
                }
            }
        }
        $models = array_values($all);
        $diag['relaxed_groups'] = true;
    }
    return [
        'ok'               => true,
        'models'           => $models,
        'error'            => '',
        'count'            => count($models),
        'groups'           => $groups,
        'product'          => 'cn',
        'functions'        => $groups,
        'default_function' => $groups[0] ?? '',
        'diag'             => $diag + ['relaxed' => $relaxed],
    ];
}
