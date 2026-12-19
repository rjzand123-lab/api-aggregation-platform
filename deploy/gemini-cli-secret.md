# Gemini CLI 渠道需要的 client_secret

> 2026-12-19 复核：文档此前声称「真实值在提交 392520d 的 git 历史里」，实际扫描
> 全部 10889 个 git 对象后，历史里只有占位符（`GOCSPX-...` / `GOCSPX-secret`），
> 没有真实密钥。真实值只在本机未跟踪的 common/config.json 里。
> 以后仍然只许写进未跟踪的配置文件，文档里不要出现真实值。

Gemini CLI 渠道的 OAuth 刷新需要 Google 桌面客户端的 `client_secret`。
它属于 Google 认定的密钥形态（GitHub push protection 会直接拒绝推送），
所以**不能写进源码**，必须放在站点根的配置文件里（未被 git 跟踪）。

## 配置位置

`/www/wwwroot/<站点>/common/config.json`，加一段：

```json
{
  "gemini_cli": {
    "client_secret": "<从 Google Cloud 控制台取，勿提交到 git>"
  }
}
```

老部署如果配置文件仍是 `common/config.php`（早期 PHP 版本留下的），
程序同样能读，写法是：

```php
'gemini_cli' => [
    'client_secret' => '<勿提交到 git>',
],
```

当前服务器**已配置**（长度 35），无需操作。

## 服务如何读取

服务启动时读 `common/config.json`（不存在则回退 `common/config.php`），
解析 `gemini_cli.client_secret` → `Config.GeminiCLI.ClientSecret`。
读取是纯文本解析，**不需要机器上装 PHP**。

缺这段时该渠道**不可用**，后台刷新会给出明确提示：

> 服务端未配置 Gemini CLI 的 OAuth client_secret（common/config.json 的 gemini_cli.client_secret），该渠道暂不可用

不影响其它渠道。

## 检查是否已配置

不需要 PHP，任选一条：

```bash
# 用 jq（新格式配置）
cd /www/wwwroot/<站点>
jq -r '.gemini_cli.client_secret // "" | if .=="" then "未配置" else "已配置" end' common/config.json
```

```bash
# 没有 jq 时用 python3
cd /www/wwwroot/<站点>
python3 -c "import json;c=json.load(open('common/config.json'));print('已配置' if c.get('gemini_cli',{}).get('client_secret') else '未配置')"
```

老格式 `common/config.php` 的部署，直接看文件里 `gemini_cli` 段的
`client_secret` 是否有值即可（这是文本文件，不需要 PHP 解释器）。
