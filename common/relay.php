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

/** 反代类型是否对某用户开放（管理员账号默认放行） */
function relay_user_allowed(?array $user): bool
{
    if ($user === null) {
        return false;
    }
    return (int)($user['relay_enabled'] ?? 0) === 1;
}
