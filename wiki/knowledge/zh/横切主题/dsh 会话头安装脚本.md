---
kind: knowledge
name: dsh 会话头安装脚本
category: 运维
scope: 项目
source_files:
  - static/tools/dsh-session-header.mjs
  - user/guide.html
---

# dsh 会话头安装脚本

## 是什么

一个可直接下载执行的 node 脚本（`static/tools/dsh-session-header.mjs`），给 dsh 装一个小插件，
让发往本站的请求带上 `X-Session-Id`。网关的会话粘性靠这个头认出「同一段对话」；
dsh 默认不发，只能退回内容指纹，长对话里指纹会变，表现为同一段对话偶尔换账号。

## 为什么放在 static/tools 下

`/scripts`、`/tools`、`/docs` 都在网关的敏感前缀黑名单里（不可公开下载），
`/static/` 可公开读取且不含敏感信息，因此脚本放在这里，用户可用一行命令下载。

## 行为约定

- 幂等：配置里已有 `aiapi-session-header` 就跳过写入，只更新插件文件
- 只动两处：`$DSH_HOME/plugins/aiapi-session-header/`（新建）与 profile 的 `cordis.patch.yml`（追加一条 `insert`）
- 必须用 `insert` 形式：patch 文件里裸写 `- id:` 只会被当作「覆盖已有插件」，新插件会被静默忽略
- 插件只对 `provider === 'aiapi'` 生效，不发正文、不改模型参数；编号做白名单字符校验
- 不联网、不装依赖；找不到 profile 目录时报错退出，不写半截配置

## 撤销

删掉插件目录与 profile 配置里那条 `aiapi-session-header`，重启 dsh。
