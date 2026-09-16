# API 接口文档

<cite>
**本文引用的文件**   
- [v1/index.php](file://v1/index.php)
- [api/user.php](file://api/user.php)
- [api/admin.php](file://api/admin.php)
- [api/_init.php](file://api/_init.php)
- [docs/README.md](file://docs/README.md)
</cite>

## 目录
1. [简介](#简介)
2. [接口总览](#接口总览)
3. [OpenAI 兼容网关](#openai-兼容网关)
4. [用户端 API](#用户端-api)
5. [管理后台 API](#管理后台-api)
6. [认证流程](#认证流程)
7. [结论](#结论)

## 简介

系统对外提供两类 API：**OpenAI 兼容网关**（`/v1/*`，给任意客户端用 Bearer 密钥调用）与**站点业务 API**（`api/user.php`、`api/admin.php`，给管理后台与用户中心前端用 Cookie 会话调用）。网关路径由 nginx 伪静态 rewrite 到 `v1/index.php`，业务 API 通过 `?route=...` 参数分发路由，全部返回 JSON。

## 接口总览

| 方法 | 路径 | 认证 | 说明 |
|------|------|------|------|
| POST | `/v1/chat/completions` | Bearer 密钥 | OpenAI 对话补全（含流式 SSE） |
| POST | `/v1/responses` | Bearer 密钥 | OpenAI Responses 协议（自动转换） |
| GET | `/v1/models` | Bearer 密钥 | 模型列表（带档位前缀） |
| GET | `/v1/user/balance` | Bearer 密钥 | DeepSeek 兼容余额查询（站内钱包） |
| POST | `api/user.php?route=...` | Cookie 会话 | 用户端业务（见下） |
| POST | `api/admin.php?route=...` | Cookie 会话 | 管理后台业务（见下） |

## OpenAI 兼容网关

### 请求示例
```bash
curl https://你的域名/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer <客户端密钥>" \
  -d '{"model":"auto","messages":[{"role":"user","content":"你好"}],"stream":true}'
```

### 关键行为
- **自动选模型**：不传 `model` 或 `model=auto` → 密钥档位内随机分配，失败自动换下一个
- **档位前缀**：模型 id 带 `free/`、`mid/`、`high/` 前缀；请求可用前缀模型名精确限定档位
- **多模态守卫**：请求带图片/附件而目标模型不支持视觉时，返回明确中文报错（不透传上游隐晦 400）
- **max_tokens 截断**：上限 65536，超限截断防巨型输出
- **流式转发**：SSE 透传，期间发注释行保活；复读检测（同一短句连续重复 ≥6 次）截断补发 `[DONE]`
- **错误格式**：OpenAI 风格错误体 `{"error":{"message":...,"type":...,"code":...}}`，如 `403 key_type_mismatch`

### 余额接口（DeepSeek 兼容）

`GET /v1/user/balance`：Bearer 密钥认证，返回 DeepSeek 官方形状的**站内钱包**余额，供 Harness 挂件等客户端直接解析：

```json
{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"110.00","granted_balance":"10.00","topped_up_balance":"100.00"}]}
```

- 金额为字符串、2 位小数（`billing_fmt`）；`total_balance`=钱包总余额，`granted_balance`=赠送部分（`granted_expire_at` 过期自动清零），`topped_up_balance`=充值部分 `max(0, balance-granted)`
- 超级密钥（不挂钱包）→ `is_available` 恒 true、金额报 0；普通用户 → `is_available = balance>0 || !billing_enforced()`
- 注意区分：本接口查**站内钱包**；后台/个人中心「查询余额」（`source_test` 的 `balance` route）查的是**上游账号配额**；站内 6 位精度明细另走 `api/user.php?route=wallet`

**章节来源**
- [common/balance-api.php](file://common/balance-api.php)
- [v1/index.php](file://v1/index.php)

**章节来源**
- [v1/index.php](file://v1/index.php)
- [common/proxy-request.php](file://common/proxy-request.php)

## 用户端 API

`api/user.php?route=...`（Cookie 会话，写操作需 `X-CSRF-Token`）：

| route | 方法 | 权限 | 说明 |
|-------|------|------|------|
| login / logout / csrf / me | POST/GET | 公开/登录 | 会话与我的信息 |
| keys / key_create / key_toggle / key_delete | POST | 登录+CSRF | 我的密钥管理（仅本人） |
| source_list / source_save / source_test / source_manage | POST | 登录+CSRF | 我的 API 源（用户自接源） |
| wallet / balance_logs | POST | 登录+CSRF | 钱包余额与流水 |
| redeem | POST | 登录+CSRF | 充值码兑换 |

**权限要点**：用户只能操作 `WHERE user_id=?` 属于自己的密钥/源；建密钥类型 ≤ 用户等级；全部参数绑定。

**章节来源**
- [api/user.php](file://api/user.php)
- [api/user-routes/](file://api/user-routes)

## 管理后台 API

`api/admin.php?route=...`（管理员会话，写操作需 `X-CSRF-Token`）：

| route | 权限 | 说明 |
|-------|------|------|
| login / logout / csrf / me | 公开/管理员 | 会话管理 |
| dashboard | 管理员 | 统计卡 + Token + 今日各源 |
| sources / source_save / source_delete / source_toggle / source_clone | 管理员+CSRF | API 源增删改/复制 |
| source_test / balance | 管理员+CSRF | 测试连接 / 查余额 |
| keys / key_create / key_toggle / key_delete | 管理员+CSRF | 客户端密钥管理 |
| users / user_create / user_set_level / user_toggle / user_reset_pass | 管理员+CSRF | 用户管理（含创建账号） |
| logs | 管理员 | 请求日志（筛选 + 分页） |
| proxy / mihomo_token | 管理员+CSRF | 代理设置与 mihomo 管理 |
| billing / prices / price_save / redeem | 管理员+CSRF | 计费配置 / 价格表 / 充值码 |

**权限要点**：后台全部接口要求管理员会话；写操作要求 CSRF 头；`/api/admin.php` 路径固定、有会话+CSRF+限速保护。

**章节来源**
- [api/admin.php](file://api/admin.php)
- [api/admin-routes/](file://api/admin-routes)

## 认证流程

```mermaid
sequenceDiagram
    participant C as OpenAI兼容客户端
    participant G as v1网关
    participant A as 鉴权模块
    participant R as 路由选源
    participant U as 上游API
    C->>G: POST /v1/chat/completions + Bearer密钥
    G->>A: 哈希比对 client_keys
    A-->>G: 密钥类型/用户
    G->>G: 档位校验（跨档位403）
    G->>R: 按优先级选源+选密钥
    R->>U: 转发请求（失败自动切换）
    U-->>G: 响应/SSE流
    G-->>C: OpenAI格式响应
```

**图表来源**
- [common/auth-client-key.php](file://common/auth-client-key.php)
- [common/router.php](file://common/router.php)

## 结论

1. 对外只有 OpenAI 兼容协议，客户端接入零适配
2. 业务 API 路由化（`?route=`）且按用户端/管理端分离，权限边界清晰
3. 网关鉴权、档位校验、路由选源、转发、计费在单链路内完成
4. 所有写操作 CSRF 保护，外部输入参数绑定防注入
