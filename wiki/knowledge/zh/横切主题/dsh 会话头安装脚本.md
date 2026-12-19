---
kind: knowledge
name: dsh 会话头安装脚本
category: 运维
scope: 项目
source_files:
  - static/tools/dsh-session-header.mjs
  - static/tools/dsh-session-header.ps1
  - user/guide.html
---

# dsh 会话头安装脚本

> 2026-12-19 复核：`user/guide.html` 顶部新增「新手五步上手」文字版卡片，下方 dsh 会话头安装说明与命令示例未变，本卡结论不受影响。

## 是什么

安装本体是一个可直接下载执行的 node 脚本（`static/tools/dsh-session-header.mjs`）；Windows 另有 `static/tools/dsh-session-header.ps1` 启动器，负责在 PATH 找不到 `node` 时寻找 dsh/Node 运行时并调用本体。两者给 dsh 装一个小插件，
让发往本站的请求带上 `X-Session-Id`。网关的会话粘性靠这个头认出「同一段对话」；
dsh 默认不发，只能退回内容指纹，长对话里指纹会变，表现为同一段对话偶尔换账号。

## 为什么放在 static/tools 下

`/scripts`、`/tools`、`/docs` 都在网关的敏感前缀黑名单里（不可公开下载），
`/static/` 可公开读取且不含敏感信息，因此脚本放在这里，用户可用一行命令下载。

## 跨平台与路径（2026-12-10 更新）

- 安装脚本只用 Node 内置模块，Windows PowerShell 用 `Invoke-WebRequest` 下载，macOS / Linux 用 `curl`；不需要 bash、管理员权限或执行 PowerShell 脚本。
- `DSH_HOME` 会 `path.resolve` 成绝对路径；安装脚本用 `--site` 传入本站地址后，会扫描所有 profile 的 `cordis.patch.yml`/`cordis.yml`（DSH 配置，不在本仓库），按 `providers.*.baseURL` 的 host 匹配出实际使用的 profile 与 provider 名；找不到匹配时退回 `--profile`/`DSH_PROFILE`/默认 profile，并明确提示「没有找到指向本站的线路」。生成插件按 `request.baseURL` 的 host 匹配本站，不再写死 provider 名；无 `--site` 时退回按 `aiapi` 匹配。
- 写入 YAML 的插件名统一为 `file://` URL：POSIX 为 `file:///home/...`，Windows 为 `file:///C:/Users/...`，UNC 为 `file://server/share/...`。
  不能直接写 `C:/...`：ESM 可能把 `C:` 当成 URL scheme。反斜杠也不能直接进 YAML 双引号字符串。
- `portableConfigPath` 显式识别 Windows 盘符与 UNC，不依赖运行平台，因此可在 Linux 上测试 Windows 输入。
- 指南的 Python OpenAI / Anthropic 示例均用 `extra_headers`，Vercel AI SDK 用 provider `headers`，并强调同一对话复用同一 ID。
- Windows 启动器按 `-NodePath`、`DSH_NODE_EXECUTABLE`、PATH、常见安装目录、nvm/fnm/Volta/Scoop、运行中的 dsh/Node 进程顺序找候选；候选需通过 Node ≥18 探测（10 秒超时），全部失败后再搜索 dsh 安装目录。
- 启动器通过 `ProcessStartInfo.Arguments` 传参，路径做双引号转义；设置 `ELECTRON_RUN_AS_NODE=1` 以兼容 Electron 版 dsh，不改用户环境变量。下载仅允许 HTTPS，或使用 `-MjsPath` 已审阅的本地文件。
- 指南要求用 `powershell.exe -NoProfile -ExecutionPolicy Bypass -File ...` 启动，仅本次进程绕过执行策略，不修改系统设置。
- 实际 Windows 机器未在本环境运行验证；已用 PowerShell 7.5 真实引擎验证缺失环境变量、PATH 无 Node、坏候选回退、重复执行、HTTPS 下载安装；语法解析 0 错误。Node 本体另验证过路径转换、YAML 解析、file URL import、幂等。

## 行为约定

- 幂等：配置里已有 `aiapi-session-header` 就跳过写入，只更新插件文件
- 只动两处：`$DSH_HOME/plugins/aiapi-session-header/`（新建）与 profile 的 `cordis.patch.yml`（追加一条 `insert`）
- 必须用 `insert` 形式：patch 文件里裸写 `- id:` 只会被当作「覆盖已有插件」，新插件会被静默忽略
- 插件只对本站线路生效（传了 `--site` 时按 `request.baseURL` 的 host 判断，否则按 provider 名 `aiapi`），不发正文、不改模型参数；编号做白名单字符校验
- 不联网、不装依赖；找不到 profile 目录时报错退出，不写半截配置

## 撤销

删掉插件目录与 profile 配置里那条 `aiapi-session-header`，重启 dsh。

## 复核记录

- 2026-12-12：核对 `static/tools/dsh-session-header.mjs`、`dsh-session-header.ps1` 两个源文件。`DSH_HOME`/`DSH_PROFILE`/`portableConfigPath`/`aiapi-session-header`/`cordis.patch.yml`、`insert` 形式、只动两处、幂等等断言均与代码一致；脚本确实用 Node 内置模块、Windows 走 ps1 启动器。结论与代码一致，未改动。

- 2026-12-15：`user/guide.html` 自 2026-12-12 以来只有 `sidebar-data.js` 的 `?v=` 随侧栏内容哈希刷新，指南页里引用安装脚本的说明与命令示例未变；`static/tools/` 下两个脚本本身零改动。本卡结论不变。

- 2026-12-19：安装脚本增加 `--site` 自动识别（按 `baseURL` 匹配 profile 与 provider），Windows 启动器增加 `-Site` 透传；指南里的安装命令补上 `-Site` / `--site`，并说明找不到本站线路时的提示。已用临时 DSH_HOME 验证匹配、回退、幂等与插件只给本站 host 加头。


> **2026-12-19 已复核（碎片合并）**：本轮把 187 个 `_partN` 碎片合回原文件或按职责改名，本卡引用的源文件随之合并；结论未变，行号与文件名已按当前代码复核。
