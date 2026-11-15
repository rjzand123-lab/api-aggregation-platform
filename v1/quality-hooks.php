<?php
/**
 * v1 主链路上的「质量保障钩子」集中入口
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 4 章（①–⑪ 的钩子点）。
 * 为什么单独一个文件：主链路的职责是「路由 → 选源 → 转发 → 输出」，
 * 五套诊断/校验/预算逻辑直接铺在 v1/index.php 里会让主干不可读，
 * 也把该文件顶到 300 行以上（项目规约：单文件 ≤200 行）。
 * 这里把「在哪个时机、调哪些模块」的编排收拢成三个函数，index.php 只留三行调用。
 *
 * 三个时机（全部都在设计允许的位置，不进入流式回调、不查库）：
 *   hook_request   —— 协议归一之后（③⑤⑧ 之前）：结构诊断 + 模块 C 校验
 *   hook_upstream  —— 发上游之前（⑦⑧）：模块 A 预算/裁剪 + 模块 D 参数档案 + 模块 B 身份
 *   hook_response  —— 上游返回之后（⑩）：模块 B 身份变更留痕
 * （模块 E 的状态分类放在 response-handler 里，因为「客户端是否断开」写完才知道）
 *
 * 关联：v1/index.php（调用方）、common/quality-*.php、common/context-budget.php、
 *       common/param-profile.php、common/model-identity-record.php、common/response-state.php。
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/quality-request.php';
require_once __DIR__ . '/../common/protocol-validate.php';
require_once __DIR__ . '/../common/context-budget.php';
require_once __DIR__ . '/../common/param-profile.php';
require_once __DIR__ . '/../common/model-identity-record.php';
require_once __DIR__ . '/../common/thinking-mode.php';

/**
 * 入站钩子：记录请求结构（P1）+ 协议结构校验（模块 C）。
 *
 * @param array      $body         协议归一后的请求体
 * @param string     $clientProtocol chat / responses / anthropic
 * @param array|null $rawBody       归一前的原始体（模块 C 对比 system/顺序用）
 */
function quality_hook_request(array $body, string $clientProtocol, ?array $rawBody): void
{
    quality_record_request($body, $clientProtocol);
    protocol_validate_body($body, $rawBody);
}

/**
 * 出站钩子：上下文预算/裁剪（A）→ 记录实际发送形态（P1）→ 参数分级（D）→ 身份记录（B）。
 *
 * 顺序是设计第 4 章定的：⑧ 裁剪必须在 ⑦ 参数适配之后、⑨ 转发之前；
 * 裁剪后要重新记 prompt_chars_sent（否则记的是裁剪前的值，即设计 G9 的老问题）。
 *
 * @param array  $upstreamBody 已按源映射的请求体（返回裁剪后的版本）
 * @param array  $source       实际使用的源
 * @param string $model        源内模型名
 * @param array  $body         客户端请求体（原样，用于 public model 与 P3 判定）
 * @param array  $client       客户端密钥行
 * @return array 处理后的请求体
 */
function quality_hook_upstream(array $upstreamBody, array $source, string $model, array $body, array $client): array
{
    // 模块 A：透明模式只估算+告警；平衡/保护才裁剪（见 common/context-budget.php）
    $upstreamBody = ctx_apply($upstreamBody, $source, $model);
    // 裁剪后覆盖实际发送的字符数/模型名/协议
    quality_record_upstream($source, $upstreamBody);
    // 模块 D：参数档案（纯内存字符串）；P3 拒绝在下方单独做，便于给出明确错误
    $reject = param_guard_reject_reason($body, $source, $model);
    if ($reject !== '') {
        client_api_error($reject, 400, 'unsupported_parameter');
    }
    param_profile_record($upstreamBody, thinking_mode_effective($source, $model));
    // 模块 B：身份四元组（前三段；账号在 failover 内部才确定）
    model_identity_record($body, $client, $source, $model, (string)($upstreamBody['model'] ?? ''));
    return $upstreamBody;
}

/**
 * 响应钩子：身份变更留痕（模块 B）。
 *
 * 模块 E（响应五类状态）不在这里判——它需要「客户端是否已断开」这一信息，
 * 只有真正写完响应之后才准确，因此统一在 v1/response-handler.php 里判定。
 *
 * @param array  $resp      代理返回（result/source/model）
 * @param array  $source    最初选中的源（对比是否换源）
 * @param string $model     最初选中的模型（对比是否换模型）
 * @param bool   $autoMode  是否自动选模型（决定「换模型」是否合法）
 */
function quality_hook_response(array $resp, array $source, string $model, bool $autoMode): void
{
    $used = $resp['source'] ?? $source;
    $usedModel = (string)($resp['model'] ?? $model);

    // 模块 B：换源 / 换模型留痕
    if ((int)($used['id'] ?? 0) !== (int)($source['id'] ?? 0)) {
        model_identity_record_change('failover_source_switch', (int)($source['id'] ?? 0), (int)($used['id'] ?? 0));
    }
    $changed = (string)(quality_record_get('model_identity_changed') ?? '');
    if ($usedModel !== $model && $changed !== '1') {
        model_identity_record_change($autoMode ? 'auto_mode_model_switch' : 'failover_model_switch');
    }
    // 显式指定模型却被换掉：guard 开启且尚未输出任何内容时才拦截（不能撤回半截流式回答）
    if (quality_flag('model_identity_guard') && $usedModel !== $model && !$autoMode && !headers_sent()) {
        client_api_error(
            '模型身份校验未通过：本次请求本该使用 "' . $model . '"，实际却切到了 "' . $usedModel . '"。'
            . '已按配置拦截；如需允许自动换模型，请让客户端不指定模型（auto）。',
            502,
            'model_identity_violation'
        );
    }
}