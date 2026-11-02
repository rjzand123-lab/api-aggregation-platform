<?php
/**
 * WorkBuddy 模型目录拉取（protocol=workbuddy 专用）
 *
 * 职责单一：只负责「从上游取模型列表并归一成后台可用的形状」。
 * 与 workbuddy-upstream.php（请求头/请求体）分离，是因为模型目录接口
 * 与 chat 路径无关（见下方注释），失败模式也完全不同。
 *
 * 关联文件：
 *   - common/workbuddy-upstream.php  workbuddy_upstream_headers / workbuddy_chat_base
 *   - common/probe-source.php        source_probe_models 在 protocol=workbuddy 时分派到这里
 */
declare(strict_types=1);

require_once __DIR__ . '/workbuddy-upstream.php';

/**
 * 把 WorkBuddy 目录响应归一成 [{id, vision}] 列表。
 *
 * 视觉能力只信上游声明（supportsImages 或 input_modalities 含 image），
 * 不按模型名猜测——避免「勾了但实际不支持图片」的误导。
 *
 * @param array $list 上游 data.models 数组元素
 * @return array<int,array{id:string,vision:bool}>
 */
function workbuddy_parse_model_list(array $list): array
{
    $out = [];
    foreach ($list as $m) {
        if (!is_array($m)) {
            continue;
        }
        $id = (string)($m['id'] ?? '');
        if ($id === '') {
            continue;
        }
        $vision = ($m['supportsImages'] ?? false) === true;
        if (!$vision && is_array($m['input_modalities'] ?? null)) {
            $vision = in_array('image', $m['input_modalities'], true);
        }
        // 积分倍率：上游以字符串给出（如 "x0.34 credits" / "×0.03"），
        // 解析成数值倍率供前端显示「哪个贵一眼可见」；解析不出留 null 不猜。
        $credits = is_string($m['credits'] ?? null) ? (string)$m['credits'] : '';
        $multiplier = null;
        if ($credits !== '' && preg_match('/[x×]\s*([0-9]+(?:\.[0-9]+)?)/iu', $credits, $mm)) {
            $multiplier = (float)$mm[1];
        }
        $out[] = [
            'id'         => $id,
            'vision'     => $vision,
            'credits'    => $credits,
            'multiplier' => $multiplier,
            'name'       => (string)($m['name'] ?? ''),
            'tools'      => ($m['supportsToolCall'] ?? false) === true,
        ];
    }
    return $out;
}

/**
 * 从 WorkBuddy 拉模型目录。
 *
 * 目录接口必须是 GET {chat_base}/v3/config（产品文档），返回
 *   {"code":0,"data":{"models":[{"id":"glm-5.3","name":"GLM-5.3","supportsImages":false,...}]}}
 *
 * 历史踩坑（2026-11-02 实测）：旧实现读 /console/enterprises/personal/models，
 * 该控制台目录在国际版 www.workbuddy.ai 上直接返回 500（APISIX 网关报错），
 * 国区也可能随产品调整失效。DSH 插件 dsh-workbuddy-trae-qoder-connect 早已统一
 * 改读 /v3/config——它就是桌面客户端自己拉的「产品文档」，模型阵容与客户端
 * 选择器一致，且国区/国际版同一路径。
 *
 * UA 需是 App 形状（见 workbuddy_upstream_headers）；/v3/config 按 UA 分流模型
 * 阵容，用错 UA 可能拿到 CLI 子集或被拒（400/12403）。
 *
 * @return array{ok:bool,models:array,url:string,error:string}
 */
function workbuddy_probe_models(array $source, string $key): array
{
    $cred   = workbuddy_parse_credential($key);
    $domain = $cred !== null ? (string)$cred['domain'] : '';
    $url    = workbuddy_chat_base($domain) . '/v3/config';

    $r = workbuddy_catalog_get($url, workbuddy_upstream_headers($cred ?? [], $key), $source);
    if ($r['err'] !== '') {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '请求失败：' . $r['err']];
    }
    if ($r['http'] < 200 || $r['http'] >= 300) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => 'HTTP ' . $r['http'] . '：无法获取模型目录'];
    }
    $j = json_decode($r['body'], true);
    $list = is_array($j) && is_array($j['data'] ?? null) ? ($j['data']['models'] ?? null) : null;
    if (!is_array($list)) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '响应结构不是 WorkBuddy 产品文档（无 data.models 数组）'];
    }
    return ['ok' => true, 'models' => workbuddy_parse_model_list($list), 'url' => $url, 'error' => ''];
}

/**
 * GET 一次目录接口（含附加头合并与可选代理）。
 *
 * @param array<string> $headers 已构造好的请求头
 * @param array         $source  API源记录（取 extra_headers / use_proxy）
 * @return array{http:int,body:string,err:string}
 */
function workbuddy_catalog_get(string $url, array $headers, array $source): array
{
    // 不调用 merge_extra_headers()：它定义在 proxy-upstream.php，而后者 require 本文件链路，
    // 形成循环依赖。此处内联同等逻辑：过滤含 CR/LF 的键值，防请求头注入。
    $extra = json_decode((string)($source['extra_headers'] ?? ''), true);
    if (is_array($extra)) {
        foreach ($extra as $k => $v) {
            $k = (string)$k;
            $v = (string)$v;
            if ($k === '' || strpbrk($k, "\r\n") !== false || strpbrk($v, "\r\n") !== false) {
                continue;
            }
            $headers[] = $k . ': ' . $v;
        }
    }
    $ch = curl_init($url);
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 5,
        CURLOPT_TIMEOUT        => 20,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_HTTPHEADER     => $headers,
    ]);
    if (!empty($source['use_proxy'])) {
        curl_apply_proxy($ch, $source);
    }
    $raw  = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = curl_error($ch);
    return ['http' => $http, 'body' => is_string($raw) ? $raw : '', 'err' => $err];
}
