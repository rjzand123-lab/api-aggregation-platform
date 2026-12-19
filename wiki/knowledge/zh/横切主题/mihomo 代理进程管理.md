---
kind: architecture
name: mihomo 代理进程管理
category: 横切主题
scope:
  - internal/app/mihomo*.go
  - internal/app/proxy.go
source_files:
  - internal/app/mihomo.go
  - internal/app/mihomo.go
  - internal/app/mihomo.go
  - internal/app/proxy.go
---

## 结论

mihomo 由 Go 进程自己托管（保活 + 配置生成 + 启停），不再依赖 PHP 与 crontab。
订阅 YAML **必须**做三项安全覆盖，少一项就等于把代理控制权交给订阅商。

## 一、为什么改为内置

`mihomo.go` 文件头（L3-16）说明：原方案依赖 www 用户的 crontab 每分钟跑 `keepalive.sh`（已删除），
而那个脚本里生成配置要调 PHP（`gen-config.php` → `bootstrap.php` → PDO 读 settings）。
Go 重写后整条链路不再需要 PHP 与 cron：

| 职责 | 实现 |
|------|------|
| 启停 | `MihomoControl` 写标记文件（保持与旧后台协议兼容） |
| 保活 | `MihomoKeepAlive` 每分钟被 scheduler 调用，未运行则拉起 |
| 更新 | 发现 `update.flag` 时拉订阅、生成 `config.yaml`、重启进程 |

## 二、保活的顺序

`MihomoKeepAlive()`（L49）与 PHP 脚本一致：`stop.flag` → `update.flag` → 未运行则启动。

- 用 `mihomoManageMu.TryLock()` 串行化（L50）：scheduler 每分钟一轮，
  但后台手动「更新订阅」也会触发一次；两轮撞在一起会同时写 `config.yaml` 并各自拉进程，
  造成配置半写 + 双进程；
- 未安装（`proxy/mihomo` 不存在）时静默跳过；
- 没有 `config.yaml` 时不启动（L84-86）。

## 三、子进程与锁 fd

`mihomoStart()`（L93）的关键点写在 L106-108：PHP 侧拉起子进程时用 `3>&-` 关闭继承的锁 fd，
否则 flock 被 mihomo 永久持有，下一轮保活拿不到锁，保活静默失效。

Go 侧的处理是 `SysProcAttr{Setpgid: true}` 且**不额外继承 fd**——
go 进程本身不开锁 fd，子进程默认只继承 0/1/2，等价于那个修复。

启动后异步 `cmd.Wait()` 避免僵尸进程；再轮询最多 8 秒等 7890 端口就绪，
**失败也返回 nil**——下一轮保活会再试（L122-131）。

## 四、停止不能 pkill -f

`mihomoStop()`（L140）的注释写得很直接（L137-139）：

```
不能用 pkill -f "mihomo -d"：-f 匹配整条命令行，连「命令行里正好含这几个字」
的 shell/编辑器/日志查看进程都会被一起 SIGTERM（本机实测把自己所在的 shell 杀掉了）
```

停止方式按优先级：本进程持有的子进程 → `mihomo.pid` 文件 → `pkill -x mihomo`（精确进程名）。
每一级都要轮询确认 7890 已停止，最后一级超时时记日志而不是静默返回。

## 五、配置生成：只支持单订阅

`MihomoRegenerateConfig()`（`internal/app/mihomo.go:183`）：

- 订阅链接读 `settings.proxy` 的 `sub_url`，回退 `proxy/sub_url.txt`（`mihomoSubURLs` L76）；
- **多于一个订阅时明确报错**（L33-36）：PHP 侧合并逻辑 400 行，当前部署只有一个订阅，
  「宁可明确失败，也不要生成半截配置让 mihomo 起不来」；
- 单订阅原样保存订阅 YAML（保留机场自己的分组与 rules），只做安全调整 + 补 tun 段。

tun 段按 `settings.proxy` 的 `tun_enable` 决定，开启时附加
`stack: system` / `dns-hijack: [any:53]` / `auto-route` / `auto-detect-interface` / `mtu: 9000`（L59-63）。

写成功后更新 `sub_updated.txt` 时间戳供后台展示。

## 六、三项强制安全覆盖

`secureYAML()`（`internal/app/mihomo.go:336`）用三条正则强制覆盖：

| 项 | 强制值 | 不覆盖的后果 |
|----|--------|--------------|
| `allow-lan` | `false` | 局域网内任何人可用这个代理 |
| `bind-address` | `'127.0.0.1'` | 同上 |
| `external-controller` | `'127.0.0.1:9091'` | 订阅商自带 9090 已被系统占用，且暴露即等于交出代理控制权 |

另外 `mixed-port:` 缺失时补一行 `mixed-port: 7890`。

## 七、订阅链接的 SSRF 校验

`validateSubURL()`（`internal/app/mihomo.go:259`）要求 http/https 且**解析后**不得是
`IsLoopback` / `IsPrivate` / `IsLinkLocalUnicast` / `IsUnspecified` 地址。
先做 `net.LookupIP` 再逐 IP 判断，而不是只看主机名字符串。

`fetchSub()`（L127）用多 UA 轮试（`subUAs`：clash-verge / mihomo / ClashforWindows）——
注释说明部分机场按 UA 返回不同格式。判定成功需要 `StatusCode < 400` **且**响应体含 `proxies:`。
TLS 校验是关闭的（`InsecureSkipVerify: true`），注释说明机场证书常见自签/链不全，PHP 侧同样关闭。

## 八、本地控制 API 的超时

`mihomoAPI()`（`internal/app/proxy.go:199`）把超时收紧到连接 1 秒 / 总 3 秒：
注释说明 mihomo 假死时否则会拖住请求数十秒。响应体读取上限约 256KB。

`MihomoControl()`（L17）只写标记文件并返回「已提交，cron 将在 1 分钟内处理」；
`update` 动作前先检查是否配置了订阅链接，未配置直接报错不提交。

`MihomoNodes()`（L90）按 type 分两类：代理节点（`Vless` / `Trojan` / `Hysteria2` /
`Shadowsocks` / `Vmess` / `Http` / `Socks5`）与分组（`Selector` / `URLTest` / `Fallback`），
延迟取 `history` 最后一项的 `delay`，`<= 0` 视为无有效延迟。
名字为 `AI服务` 的分组的 `now` 被单独返回。

`MihomoSelect()`（L137）的注释说明 mihomo 切换成功返回 204 无 body，
此时 API 返回 nil 也可能成功，因此用「切换后再查分组」确认，比看返回值可靠。

## 变更影响

- `secureYAML` 的三条正则不能删或放宽，否则订阅商可把控制器暴露到公网；
- `mihomoStop` 若改回 `pkill -f` 会误杀运维 shell；
- 多订阅合并未移植，直接放开 `len(subs) > 1` 会生成半截配置；
- `validateSubURL` 必须先解析 IP 再判断，只看主机名挡不住 DNS 指向内网。

## 复核记录

- 2026-12-12：核对 `internal/app/mihomo.go`、`mihomo.go`、`mihomo.go`、`proxy.go` 等 4 个源文件。`MihomoKeepAlive`（mihomo.go:49，scheduler_tasks.go:47 每分钟调）、`mihomoStart` 8 秒/16×500ms 轮询（:122-131）、`secureYAML` 三条覆盖（internal/app/mihomo.go:337-17 + mixed-port:7890）、`validateSubURL` 先 LookupIP 再判内网（internal/app/mihomo.go:259）、`mihomoAPI` 超时 1s/3s（internal/app/proxy.go:209-63）、节点/分组两组类型枚举（:109/:123）、`mihomoStop` 不用 pkill -f 等断言全部与代码一致。结论与代码一致，未改动。
