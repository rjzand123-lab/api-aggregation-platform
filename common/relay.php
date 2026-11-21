<?php
/**
 * 反代渠道协议注册表
 *
 * 职责：集中登记「反代」类上游协议。反代 = 借用第三方客户端凭据转发的通道
 * （首个实现是 WorkBuddy），与普通 openai/anthropic 源在权限上是两个世界：
 * 反代源只对「反代类型密钥」开放，普通密钥永远路由不到。
 *
 * 为什么单独成表：判定「某源是不是反代」需要到处调用（模型列表、选源、
 * 源列表过滤），但完整协议实现（workbuddy-auth/upstream/catalog/refresh）
 * 很重且只在真正转发时才需要。这里只放**轻量标识**，不 require 任何实现
 * 模块，避免把凭据解析、cURL 等拖进每次模型列表请求。
 *
 * 新增一个反代提供方的步骤：
 *   1. 在下面 relay_protocols() 增加 'foo' => ['name' => '...', ...]
 *   2. 实现 common/foo-*.php（认证/头/目录/刷新），并在 proxy-upstream.php
 *      的分派里加一支（参考 upstream_is_workbuddy 的写法）
 *   3. 后台「API源 → 新增反代」自动出现该提供方，无需改前端
 *
 * 关联：common/source-perms.php（权限判定）、common/proxy-upstream.php（转发分派）、
 *       common/probe-source.php（模型目录拉取）、api/admin-routes/source-manage.php。
 */
declare(strict_types=1);

/**
 * 已登记的反代协议。
 *
 * @return array<string,array{name:string,note:string,default_url:string,credential:string}>
 *   name         展示名
 *   note         后台卡片上的说明
 *   default_url  新建渠道时预填的上游地址
 *   credential   凭据格式提示
 */
function relay_protocols(): array
{
    return [
        'workbuddy' => [
            'name'        => 'WorkBuddy',
            'note'        => '腾讯 CodeBuddy / WorkBuddy 客户端通道，凭据为登录态 JSON（含 accessToken / refreshToken），支持自动续期',
            'default_url' => 'https://copilot.tencent.com/v2/chat/completions',
            'credential'  => '粘贴 WorkBuddy 凭据 JSON（accessToken / refreshToken / uid / domain / expiresAtMs）',
        ],
        'qoder' => [
            'name'        => 'Qoder（阿里 Qoder CN）',
            'note'        => '阿里 Qoder CN 官方客户端通道（COSY 签名 + Encode=1），凭据由管理员 PAT 登录生成，token 过期自动续期',
            'default_url' => 'https://gateway.qoder.com.cn/algo/api/v2/service/pro/sse/agent_chat_generation?FetchKeys=llm_model_result&AgentId=agent_common&Encode=1',
            'credential'  => '粘贴 Qoder 凭据 JSON（token / refreshToken / uid / machineId / expiresAtMs），可用「PAT 登录」一键生成',
        ],
        'qwen-code' => [
            'name'        => 'Qwen Code（阿里通义 CLI）',
            // 2026-11-09 实测：本机出口 IP 被 chat.qwen.ai 的 WAF 拦截（device/code 与 token 均返回 405 HTML），
            // 且官方免费额度已于 2026-04-15 停用（需 Coding Plan）。代码已就绪，等出口 IP/代理可用后再启用。
            'note'        => '阿里通义 Qwen Code CLI 通道（设备码认证）。⚠ 当前服务器出口 IP 被上游 WAF 拦截、官方免费额度已停，暂不可用',
            'default_url' => 'https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions',
            'credential'  => '粘贴 Qwen Code 凭据 JSON（accessToken / refreshToken / expiresAtMs），可用「设备码登录」一键生成',
        ],
        'iflow' => [
            'name'        => 'iFlow（心流）',
            'note'        => '心流 OpenAI 兼容通道，API Key 直填（无需 OAuth）；固定模型目录，glm-*/deepseek-r1 的 thinking 参数待实测',
            'default_url' => 'https://apis.iflow.cn/v1/chat/completions',
            'credential'  => '粘贴 iFlow API Key（可直接填裸 Key，或 {"apiKey":"...","expiresAtMs":0}）',
        ],
        'kiro' => [
            'name'        => 'Kiro（AWS Kiro IDE / Amazon Q Developer）',
            'note'        => 'AWS SSO OIDC 设备码登录（Builder ID），上游是私有 JSON + AWS Event Stream 二进制帧；凭据含 profileArn，过期自动续期',
            'default_url' => 'https://codewhisperer.us-east-1.amazonaws.com/generateAssistantResponse',
            'credential'  => '粘贴 Kiro 凭据 JSON（clientId / clientSecret / accessToken / refreshToken / expiresAtMs / profileArn / region），可用「设备码登录」一键生成',
        ],
        'gemini-cli' => [
            'name'        => 'Gemini CLI（Google Code Assist）',
            'note'        => 'Google Gemini CLI 客户端通道：OAuth 回环回调在用户桌面，服务端只能粘贴 oauth_creds.json；项目号由 loadCodeAssist 自动发现并缓存，access_token 过期自动续期',
            'default_url' => 'https://cloudcode-pa.googleapis.com/v1internal:generateContent',
            'credential'  => '粘贴 ~/.gemini/oauth_creds.json 的内容（access_token / refresh_token / expiry_date / scope / token_type，可附加 project_id）',
        ],
        'trae' => [
            'name'        => 'Trae（字节 Trae CN）',
            'note'        => 'Trae CN 桌面客户端通道：上传桌面端 storage.json（或已导出的 credential.json）由后台自动解密出凭据。⚠ token 是 JWT 且官方不自动续期，过期需重新登录并重新上传',
            'default_url' => 'https://trae-api-cn.mchost.guru/api/agent/v3/llm_utils_chat',
            'credential'  => '上传 Trae 桌面端的 storage.json（User/globalStorage/ 下），或粘贴已导出的 credential.json / dGMF 密文，后台自动解析',
        ],
    ];
}

/** 某协议是否为反代类别（未登记的协议一律按普通源处理） */
function relay_is_relay_protocol(?string $protocol): bool
{
    if ($protocol === null || $protocol === '') {
        return false;
    }
    return isset(relay_protocols()[$protocol]);
}

/** 某源是否为反代源 */
function relay_is_relay_source(array $source): bool
{
    return relay_is_relay_protocol((string)($source['protocol'] ?? ''));
}

/** 反代密钥类型（client_keys.key_type）。与档位类型 0..5 并存，语义独立 */
const KEY_TYPE_RELAY = 6;
