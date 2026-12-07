# Gemini CLI 渠道需要的 client_secret

> ⚠️ 2026-12-07 全仓审查：本文档曾把*真实的* client_secret 明文提交进仓库，
> 已替换为占位符。该值仍存在于 git 历史（提交 392520d），
> **必须在 Google Cloud 控制台轮换该 OAuth 客户端密钥**，然后只写进未被跟踪的
> common/config.php。文档里不要再出现真实值。

Gemini CLI 渠道的 OAuth 刷新需要 Google 桌面客户端的 `client_secret`。
它属于 Google 认定的密钥形态（GitHub push protection 会直接拒绝推送），
所以**不能写进源码**，必须放在站点根的 `common/config.php`（未被 git 跟踪）里。

## 配置位置

`/www/wwwroot/aiapi.yiqit.top/common/config.php`，加一段：

```php
'gemini_cli' => [
    'client_secret' => '<已从仓库移除，取值见 common/config.php>',   // 从现有 PHP 配置复制，勿提交到 git
],
```

当前服务器**已配置**（长度 35），无需操作。

## Go 侧如何读取

Go 直接读同一个 `common/config.php`（与 PHP 共用配置），
解析 `gemini_cli.client_secret` → `Config.GeminiCLI.ClientSecret`。

缺这段时该渠道**不可用**，后台刷新会给出明确提示：

> 服务端未配置 Gemini CLI 的 OAuth client_secret（common/config.php 的 gemini_cli.client_secret），该渠道暂不可用

不影响其它渠道。

## 检查是否已配置

```bash
cd /www/wwwroot/aiapi.yiqit.top
php -r '$c = require "common/config.php"; echo ($c["gemini_cli"]["client_secret"] ?? "") !== "" ? "已配置\n" : "未配置\n";'
```
