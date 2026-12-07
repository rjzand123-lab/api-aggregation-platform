# 运维：轮换 Google（Gemini CLI）OAuth client_secret

> 为什么必须做：该 client_secret 曾被明文提交进本仓库（`deploy/gemini-cli-secret.md`，
> 首次进入历史为提交 `392520d`）。**把文件里的值改成占位符并不能撤销这次暴露**——
> 值已在 git 历史里，任何克隆过仓库的人都能拿到。唯一有效的处置是**在 Google 侧作废旧密钥**。

## 一、先弄清两个东西（只有一个是密的）

| 名称 | 形态 | 是否密钥 | 是否要轮换 |
|---|---|---|---|
| **client_id** | `681255809395-xxxxxxxxxxxxxxxx.apps.googleusercontent.com` | **否**，OAuth 客户端标识是公开的 | **不用**。它出现在授权链接里，本来人人可见。代码里作为常量 `app.GeminiOAuthClientID` 保留 |
| **client_secret** | `GOCSPX-` 开头 | **是** | **必须**。代码里不写死，从 `common/config.php` 读（`app.GeminiOAuthClientSecret()`） |

代码现状（`internal/app/geminicli.go`）：

- `GeminiOAuthClientID` 是常量，替换它会导致**所有已授权的用户凭据失效**（refresh 时 client_id 不匹配），所以**不要动它**。
- `client_secret` 缺失或为空时，该渠道刷新 token 会返回明确提示，其它渠道不受影响：
  「服务端未配置 Gemini CLI 的 OAuth client_secret（common/config.php 的 gemini_cli.client_secret），该渠道暂不可用」。

> 说明：我曾尝试到 gemini-cli 官方仓库在线核对 client_id 是否确为公开常量，网络取回失败（raw.githubusercontent 不可达），
> **未能独立验证**。代码注释声称它是桌面客户端的公开常量；若你要据此判断风险，建议自己在
> <https://github.com/google-gemini/gemini-cli> 里搜一次 `681255809395` 再定。

## 二、在 Google 侧作废旧密钥（5 分钟）

1. 打开 <https://console.cloud.google.com/apis/credentials>
   （用当初创建该 OAuth 客户端的那个 Google 账号；不确定的话，先看域名归属）。
2. 在「OAuth 2.0 客户端 ID」列表里找类型为 **桌面应用 / Desktop app**、
   client_id 以 `681255809395-` 开头的那一条。
   - 找不到？说明它可能在**别人**的项目下（这类"共享客户端"常来自第三方教程/脚本仓库）。
     那就改为**自建一个**：创建凭据 → OAuth 客户端 ID → 桌面应用，拿到自己的 client_id + client_secret。
3. 点进去 → **重置密钥 / Reset secret**（或「添加密钥」后删除旧密钥）。
   记下新的 `GOCSPX-...`。
4. 旧密钥立刻失效：此后用它 refresh 会返回 `invalid_client`。

**注意**：重置后，原本用这个客户端授权的用户**下一次 refresh 会失败**（refresh_token 绑定 client_id，
client_secret 变了但 client_id 没变，通常仍能用新 secret 刷新成功；若失败，用户需重新授权一次）。
上线前先在测试账号上验证一次 refresh。

## 三、把新密钥放进服务器（不进 git）

位置：站点根的 `common/config.php`（未被 git 跟踪，权限应为 `www:www`、600）。

```php
'gemini_cli' => [
    'client_id'     => '681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j.apps.googleusercontent.com',
    'client_secret' => 'GOCSPX-这里填新值',
],
```

若你自建了新客户端，`client_id` 也要一并改成自己的。

## 四、验证（只读，不影响线上）

```bash
cd /www/wwwroot/api.yiqion.cn
# 1) 配置是否读到（不打印密钥本身，只看长度）
php -r '$c = require "common/config.php"; $s = $c["gemini_cli"]["client_secret"] ?? ""; echo "len=", strlen($s), " prefix=", substr($s,0,7), "\n";'
# 应该输出 len=35 prefix=GOCSPX-
```

真正的 refresh 是否成功，看后台「渠道 → Gemini CLI → 刷新额度/测试」的结果，或服务端日志里
`gemini` 相关条目；**不要**为了验证去重启服务（重启由你在宝塔手动点）。

## 五、收尾清单

- [ ] Google 控制台里旧密钥已作废（Reset secret 或删除）
- [ ] `common/config.php` 写入新值，属主 `www:www`，权限 600
- [ ] 配置长度校验通过（`len=35 prefix=GOCSPX-`）
- [ ] 用一个真实凭据跑一次刷新，确认渠道可用
- [ ] **不要**再往仓库里写任何 `GOCSPX-` 开头的值；`deploy/gemini-cli-secret.md` 只许留占位符
- [ ] 若历史泄露被判定为高风险，考虑对全部 Gemini 渠道用户下发「重新授权」提示

## 六、以后怎么避免同类问题

- **密钥类值一律不进仓库**：只放 `common/config.php`（未跟踪）或数据库加密列。
- 提交前 `pre-commit-check.sh` 已能拦「敏感文件」，但它不认识所有密钥形态；
  真正的兜底是**人工 grep**：`git diff --cached | grep -iE 'GOCSPX-|AKIA|sk-[A-Za-z0-9]{20,}|BEGIN [A-Z ]*PRIVATE KEY'`。
- 已经提交过的密钥，**改文件不算修好**，必须轮换 + 在文档里写清「已作废」。
