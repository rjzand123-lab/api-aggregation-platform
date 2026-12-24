# 阶段 2：统一请求引擎与协议中心 — 详细实施文档

> 依据：`docs/plan/aiapigo-implementation-plan.md` 第三章 3.1、第五章、第九章「阶段 2」。
> 前置：阶段 1（基线、模块依赖梳理、数据库迁移与回滚机制）已完成。
> 项目根：`/www/wwwroot/api.yiqion.cn`（Go，`internal/app` + `internal/httpsrv`）。

---

## 1. 目标与范围

### 1.1 目标

建立一条**唯一**的请求处理主线：客户端任意受支持协议 → 内部请求结构 → 上游协议适配 → 内部响应结构 → 客户端协议，并在主线上统一错误、流式、取消、超时、工具调用、多模态、Usage。协议差异只允许存在于「协议适配器」内，不得散落在业务代码各处。

### 1.2 范围（本阶段做）

| 编号 | 事项 | 说明 |
|---|---|---|
| S1 | 协议能力矩阵单一来源 | 替换 4 份手工协议列表 |
| S2 | 内部请求/响应结构 | 强类型结构体，取代 `map[string]any` 贯穿全链路 |
| S3 | 协议注册表 | 入站/出站适配器按协议名注册、能力声明可查询 |
| S4 | 入站协议适配器 | `/v1/chat/completions`、`/v1/responses`、`/v1/messages` 统一走引擎 |
| S5 | 上游协议适配器 | `BuildRequest` 大 switch 收敛为注册表；`/v1/messages` 与 chat 同一条链路 |
| S6 | 统一错误结构 | OpenAI / Anthropic / 认证平台三种对外形状由同一内部错误映射 |
| S7 | 统一流式管道 | 流式帧模型 + 帧适配器；私有流（qoder/gemini-cli/doubao）纳入同一管道并受透支限额约束 |
| S8 | 统一取消与分层超时 | 客户端取消透传上游；连接/首字节/空闲/总时长分层 |
| S9 | 统一工具调用 / 多模态 / Usage 结构 | 内部结构承载，转换不静默丢字段 |
| S10 | 请求流水线 | 第五章 23 步流程，明确同步/异步边界 |
| S11 | 协议兼容性测试 | 入站×出站组合矩阵 + 回归基线 |

### 1.3 不在本阶段范围

- 模型中心、供应商/渠道/账号规范化（阶段 3）。
- 调度策略、会话粘性、熔断（阶段 4）。
- 上下文窗口/Token 估算/思考参数统一（阶段 5，但内部结构需预留字段）。
- 任何 PHP 侧代码。

### 1.4 依赖（阶段 1 前置产物）

- 现有 110 个测试可稳定运行，作为回归基线。
- 模块依赖边界已梳理，`internal/app` 与 `internal/httpsrv` 的职责划分已确认。
- 数据库迁移与回滚机制可用（本阶段新增 `request_id` 列等迁移依赖它）。
- 可复现的构建与测试命令（`go test ./...`、`go build`）。

---

## 2. 现状审计结论（本阶段必须解决的问题）

| 编号 | 问题 | 证据 | 本阶段处理 |
|---|---|---|---|
| A1 | 协议清单 4 份手工列表漂移 | `internal/app/upstream.go:137-271`（11 协议 `BuildRequest` 大 switch）、`internal/app/tiers.go:87-97` `RelayProtocols`、`internal/app/relaycron.go:63` `relayAccountProtocols`、`internal/app/credential_check.go:10-65` | S1：全部改为读协议注册表 |
| A2 | kiro 可配不可用 | `internal/app/response_proto.go:30-36` 拒绝 kiro | S3：注册表显式声明 `ResponseSide=false`，选源/入口/管理端共用同一判定 |
| A3 | `/v1/messages` 独立链路与 chat 不对称（无占位日志、无 Raw 重建、无诊断袋） | `internal/httpsrv/chat.go:476-552` | S4/S5：并入统一流水线，不再单独实现一套 |
| A4 | Anthropic 上游响应侧缺转换 | `internal/app/response_proto.go:14-25`、`internal/app/response_normalize.go:14-56` | S5/S7：补 `anthropic` 响应侧（含流式）适配器 |
| A5 | qoder/gemini-cli/doubao 私有流 `guard=nil` 绕过透支限额，且 qoder/gemini 丢客户端协议转换 | `internal/app/response_proto.go:14-25` 分派 | S7：私有流帧适配器进入统一管道，统一 guard/usage/协议转换 |
| A6 | 无内部请求/响应结构，全部 `map[string]any` | 全仓库 | S2：引入 `internal/proto` 强类型结构 |
| A7 | 无统一错误结构（OpenAI/Anthropic/认证平台形状各异） | `internal/httpsrv/httplimits.go:60-68` 等 | S6：`proto.Error` + 形状映射 |
| A8 | 413 形状对 `/v1/messages` 不正确 | `internal/httpsrv/httplimits.go:60-68` 仅判断 `/v1` 前缀按 OpenAI 形状 | S6：按入站协议适配器输出错误形状 |
| A9 | 无 `request_id` 列 | 请求记录表 | S10：迁移新增列，流水线首步生成并贯穿日志/响应头 |

---

## 3. 任务清单（可交付 / 可验收）

| 任务 | 交付物 | 验收 | 依赖 |
|---|---|---|---|
| T2.1 | `internal/proto/` 包：`Request`、`Response`、`Message`、`ContentPart`、`ToolCall`、`ToolResult`、`Usage`、`Error` 结构体与校验 | 单测覆盖结构构造/校验；`go test ./internal/proto/...` 通过 | — |
| T2.2 | `internal/proto/registry.go`：协议描述符、能力矩阵单一来源 | 4 处旧列表全部改为读注册表；grep 不到第二份协议清单 | T2.1 |
| T2.3 | 入站适配器：`openai-chat`、`openai-responses`、`anthropic-messages` | 每个适配器 `Parse`/`Encode`/`EncodeStream`/`EncodeError` 单测 | T2.1 |
| T2.4 | 上游适配器：11 协议由 `BuildRequest` switch 迁出为注册项 | `upstream.go` 不再含协议 switch；旧测试全绿 | T2.2 |
| T2.5 | 统一流式管道：`StreamFrame`、帧适配器、私有流（qoder/gemini-cli/doubao）接入 | 私有流受统一 guard 约束；跨协议流式转换测试通过 | T2.1,T2.3 |
| T2.6 | 统一错误映射：内部 `proto.Error` → OpenAI/Anthropic/认证平台形状 | 413 对 `/v1/messages` 返回 Anthropic 形状；错误码表测试 | T2.1 |
| T2.7 | 取消与分层超时：`context` 透传、超时配置分层 | 客户端断开 100ms 内上游请求取消；分层超时单测 | T2.5 |
| T2.8 | 请求流水线：23 步编排，同步/异步边界明确 | 流水线单测（各阶段错误注入）；`request_id` 落库并回传响应头 | T2.3,T2.4,T2.6,T2.7 |
| T2.9 | 兼容性测试矩阵与回归基线 | 见第 6 节；`go test ./...` 全绿 | T2.8 |

---

## 4. 关键模块接口设计

### 4.1 协议能力矩阵（单一来源）

`internal/proto/registry.go`：

```go
type Capability struct {
    RequestSide  bool // 能否作为上游协议接收请求
    ResponseSide bool // 能否解析上游响应（kiro=false）
    Stream       bool // 是否支持流式
    Tools        bool // 工具调用
    MultiModal   bool // 多模态输入
    PrivateFrame bool // 是否私有帧格式（非标准 SSE）
    AccountView  bool // 是否有账号视图（积分/签到）
    Relay        bool // 是否反代协议
}

type ProtocolDesc struct {
    Name        string // 规范名，小写
    Aliases     []string
    Client      bool // 可作为入站协议
    Capability  Capability
    NewUpstream func() UpstreamAdapter // 可选，nil 表示仅入站
    NewInbound  func() InboundAdapter  // 可选，nil 表示仅上游
}

func Register(d ProtocolDesc)
func Lookup(name string) (ProtocolDesc, bool)
func All() []ProtocolDesc
func RelayProtocols() map[string]bool            // 由注册表派生
func RelayAccountProtocols() []string           // 由注册表派生
func ResponseSideUnsupported(p string) bool     // 由注册表派生
```

规则：

- 新增协议只允许改 `registry.go` 的注册表（可拆到各协议 `register_*.go` 的 `init()`）。
- `tiers.go`、`relaycron.go`、`credential_check.go`、`response_proto.go` 改为调用派生函数，不得保留字面量清单。
- 能力矩阵作为阶段 3 模型能力、阶段 5 参数转换的查询入口。

### 4.2 内部请求 / 响应结构

`internal/proto/request.go`：

```go
type Request struct {
    RequestID   string
    Protocol    string        // 入站协议规范名
    Model       string        // 公共模型名（原始）
    Stream      bool
    Messages    []Message
    Tools       []ToolDef
    ToolChoice  *ToolChoice
    ResponseFmt *ResponseFormat // json_object / json_schema / text
    MaxTokens   *int
    Temperature *float64
    TopP        *float64
    Stop        []string
    System      []ContentPart // 系统/开发者消息统一位置
    Reasoning   *Reasoning    // 预留阶段 5
    Metadata    map[string]string
    Raw         map[string]any // 原始请求（保留，用于诊断与上游透传）
    Unknown     map[string]any // 本结构不认识但客户端发送的字段（禁止静默丢弃）
}

type Message struct {
    Role    Role // system/developer/user/assistant/tool
    Parts   []ContentPart
    Refusal string // 拒绝标记
    Name    string
}

type ContentPart struct {
    Type     PartType // text/image/audio/video/file/tool_call/tool_result/thinking
    Text     string
    Media    *MediaRef // URL 或 base64 引用，不复制大块数据
    ToolCall *ToolCall
    ToolRes  *ToolResult
    Thinking string
}

type ToolCall struct {
    ID       string
    Name     string
    Arguments json.RawMessage // 保持原始 JSON 字符串
}

type ToolResult struct {
    CallID  string
    Content []ContentPart
    IsError bool
}
```

`internal/proto/response.go`：

```go
type Response struct {
    ID         string
    Model      string
    Choices    []Choice
    Usage      Usage
    StopReason StopReason // stop/length/tool_call/content_filter/error
    Raw        map[string]any
}

type Choice struct {
    Index        int
    Message      Message
    FinishReason string
}

type Usage struct {
    InputTokens      int
    OutputTokens     int
    CacheReadTokens  int
    CacheWriteTokens int
    ReasoningTokens  int
    Raw              map[string]any // 上游原始 usage，禁止丢弃
}
```

`internal/proto/stream.go`：

```go
type StreamFrame struct {
    Type       FrameType // start/delta/thinking_delta/tool_call_delta/usage/stop/error/ping
    Text       string
    ToolCallID string
    ToolName   string
    ArgsDelta  string
    Usage      *Usage
    StopReason StopReason
    Err        *Error
}

type StreamAdapter interface {
    // Decode 把上游原始帧（标准 SSE 或私有帧）解析为 StreamFrame
    Decode(raw []byte) ([]StreamFrame, error)
    // Encode 把 StreamFrame 编码为客户端协议帧
    Encode(w io.Writer, f StreamFrame) error
}
```

校验规则（`Validate()`）：

- `tool_call` 与 `tool_result` 配对（按 `CallID`），缺失配对明确报错。
- 角色合法性、空消息、消息顺序保留。
- 不支持的能力（如上游不支持多模态而请求带图）返回明确 `Error`，不静默丢弃。
- 不认识的顶层字段进入 `Unknown`，转换器决定透传或明确拒绝。

### 4.3 协议注册表与适配器接口

```go
type InboundAdapter interface {
    Protocol() string
    Parse(body map[string]any) (*Request, error)   // 含 Raw 保存
    Encode(resp *Response, raw map[string]any) (map[string]any, error)
    EncodeStream(w io.Writer, flusher http.Flusher, frames <-chan StreamFrame) error
    EncodeError(e *Error) (status int, body map[string]any)
}

type UpstreamAdapter interface {
    Protocol() string
    Build(req *Request, src map[string]any, key string) (*UpstreamRequest, error)
    NormalizeNonStream(body []byte, model string) []byte // 取代 NormalizeNonStream switch
    StreamAdapter() StreamAdapter                        // 标准 SSE 用通用实现
}
```

- 通用标准 SSE 编解码器 `sse.go` 作为默认实现；私有帧协议各自实现 `StreamAdapter`。
- `pipeSpecialProto`（`response_proto.go:14-25`）被注册表分派取代，私有流不再绕过流水线。
- kiro：注册项 `ResponseSide=false`，`Lookup` 返回后选源与入口统一拒绝（复用现有文案 `ResponseSideUnsupportedMessage`）。

### 4.4 统一错误结构

`internal/proto/error.go`：

```go
type Error struct {
    Kind       ErrorKind // auth/rate_limit/invalid_request/upstream/unsupported/timeout/canceled/internal
    Code       string    // 机器码，如 request_too_large
    Message    string    // 对外脱敏文案
    HTTPStatus int
    Upstream   *UpstreamError // 仅内部记录，不直接输出
    RequestID  string
}

func (e *Error) ForClient(protocol string) (status int, body map[string]any)
```

对外形状（由 `EncodeError` 按入站协议输出）：

| 协议 | 形状 |
|---|---|
| openai-chat / openai-responses | `{"error":{"message":...,"type":...,"code":...}}` |
| anthropic-messages | `{"type":"error","error":{"type":...,"message":...}}` |
| 管理端/认证平台 | 既有 `{ok:false,error}`（保持不动） |

修正 A8：`bodyLimit` 中间件不再按 `/v1` 前缀硬编码形状，而是按路由识别入站协议后调用 `proto.Error.ForClient(protocol)`，`/v1/messages` 超限返回 Anthropic 形状。错误详情分档：管理员完整、开发者/用户端/API 脱敏，与现有安全基线一致。

### 4.5 流式统一管道

流程：

```
上游原始流 → Upstream.StreamAdapter.Decode → []StreamFrame
          → 统一管道（guard 检查、usage 累计、诊断袋、取消监听）
          → Inbound.EncodeStream → 客户端帧
```

关键约束：

- 首帧立即 flush，不等全部生成（第五章要求）。
- 私有流（qoder/gemini-cli/doubao）由各自 `StreamAdapter.Decode` 输出 `StreamFrame`，**统一受透支限额 guard、usage 结算、客户端协议转换约束**，修复 A5。
- 客户端协议转换在管道出口完成：无论上游是 openai/anthropic/私有流，客户端 `/v1/messages` 始终收到 Anthropic SSE，`/v1/chat/completions` 始终收到 OpenAI SSE。
- `anthropic` 上游补 `StreamAdapter` 与 `NormalizeNonStream` 分支，修复 A4。

### 4.6 取消与超时

- 取消：`r.Context()` 一路透传到上游 HTTP 请求；流式读取循环 select `ctx.Done()`；客户端断开后主动关闭上游连接。
- 分层超时（配置项，带默认值）：

| 层 | 配置键 | 默认 | 行为 |
|---|---|---|---|
| 连接/建连 | `timeout.connect` | 10s | 超时归 `upstream` 可重试错误 |
| 首字节 | `timeout.first_byte` | 60s（非流式 120s） | 超时归 `timeout` |
| 流式空闲 | `timeout.stream_idle` | 60s | 空闲超时断流并记 usage |
| 单次请求总时长 | `timeout.total` | 600s | 到点取消，已产生 usage 照常结算 |

- 所有超时通过 `context.WithTimeout` 派生，禁止裸 `http.Client{Timeout}` 造成不可控整体超时。

### 4.7 请求流水线（第五章 23 步）

`internal/httpsrv/pipeline.go`（HTTP 编排层）调用 `internal/app/pipeline.go`（业务执行）：

| 步骤 | 同步/异步 | 说明 |
|---|---|---|
| 1-2 接收、生成 RequestID | 同步 | 响应头 `X-Request-Id` 回传 |
| 3-4 认证、权限额度 | 同步 | 沿用现有逻辑 |
| 5-7 解析客户端协议、原始摘要、内部请求 | 同步 | 入站适配器；Raw 保存 |
| 8-12 模型解析、配置快照、能力、上下文检查、预算预扣 | 同步 | 能力来自注册表 |
| 13-16 会话绑定、调度、上游转换、发起请求 | 同步 | 复用现有选源/故障转移 |
| 17-18 流式/普通响应、客户端协议转换 | 同步（流式持续） | 统一管道 |
| 19-21 Usage、计费、账本结算 | 同步（流结束后） | 结算不可异步丢失 |
| 22-23 请求记录、事件与指标 | 异步队列，失败重试 | 不阻塞用户响应 |

`/v1/messages` 与 chat 走同一流水线，各自仅通过 `InboundAdapter` 注册差异，消除 A3 的占位日志/Raw 重建/诊断袋缺失。

---

## 5. 数据结构 / 文件落点与迁移策略

### 5.1 新增目录

```
internal/proto/                 # 纯数据结构与接口，不依赖 app/httpsrv
  request.go                    # Request/Message/ContentPart/ToolCall/ToolResult
  response.go                   # Response/Choice/Usage/StopReason
  stream.go                     # StreamFrame/StreamAdapter
  error.go                      # Error/ErrorKind/ForClient
  registry.go                   # ProtocolDesc/Capability/Register/Lookup/All
  validate.go                   # Validate + 配对/能力检查
  adapters/openai_chat.go       # 入站 openai-chat + 上游 openai
  adapters/openai_responses.go
  adapters/anthropic.go         # 入站 anthropic-messages + 上游 anthropic 响应侧
  adapters/relay_*.go           # 11 个上游反代协议适配器（按协议拆文件）
  adapters/sse.go               # 通用标准 SSE 编解码
```

依赖方向：`proto` 不 import `app`/`httpsrv`；`app` 依赖 `proto`；`httpsrv` 依赖 `app` 与 `proto`。适配器中需要凭据解析的部分通过 `app` 注入回调或保留在 `app/upstream_*.go` 薄包装，避免循环依赖（实施时优先放 `app` 包内 `upstream_<proto>.go` 并以 `proto.UpstreamAdapter` 接口对接，减少搬迁量）。

### 5.2 改动落点

| 现有文件 | 改动 |
|---|---|
| `internal/app/upstream.go` | `BuildRequest` 大 switch 改为查注册表；仅保留公共包装 |
| `internal/app/tiers.go` | `RelayProtocols()` 改为 `proto.RelayProtocols()` 派生 |
| `internal/app/relaycron.go` | `relayAccountProtocols` 改为 `proto.RelayAccountProtocols()` 派生（SQL 字面量仍由常量表拼出） |
| `internal/app/credential_check.go` | 各协议校验注册为协议描述符的 `CredentialCheck` 函数，`CredentialError` 查表分派 |
| `internal/app/response_proto.go` | `pipeSpecialProto` 改为注册表分派；`ResponseSideUnsupported` 读注册表 |
| `internal/app/response_normalize.go` | `NormalizeNonStream` switch 改为适配器方法 |
| `internal/httpsrv/chat.go` | `handleAnthropicMessages` 并入流水线 |
| `internal/httpsrv/httplimits.go` | 413 形状按入站协议输出 |
| `internal/httpsrv/pipeline.go` | 新增：统一 HTTP 入口编排 |
| `internal/app/pipeline.go` | 新增：流水线业务执行 |
| 请求记录表迁移 | 新增 `request_id` 列（可空，建索引） |

### 5.3 迁移策略（不破坏 110 个现有测试）

1. **并行引入**：先建 `internal/proto` 与适配器，不删除旧函数；旧函数内部改为调用新实现（如 `RelayProtocols()` 返回注册表派生值），保证旧测试断言不变。
2. **行为等价优先**：适配器 `Parse`/`Encode` 输出必须与现有转换函数逐字段等价，用「旧函数 vs 新适配器」对照测试锁定。
3. **分端点切换**：先切 `/v1/chat/completions`，再切 `/v1/responses`，最后切 `/v1/messages`；每次切换后跑全量 `go test ./...`。
4. **配置开关**：`pipeline.enabled` 默认 true，出问题时可按端点灰度回退旧路径（阶段 2 结束后在阶段 3 移除开关与旧路径，不留失效标记）。
5. **数据库迁移可重复**：`request_id` 列使用「存在则跳过」的幂等迁移，附回滚 SQL。
6. **兼容层清理**：切换完成后删除被取代的旧转换函数与开关，不保留注释掉的代码。

---

## 6. 测试与验收标准

### 6.1 单元测试（新增文件）

| 文件 | 用例 |
|---|---|
| `internal/proto/registry_test.go` | `TestRegistryLookup`、`TestRelayProtocolsDerived`、`TestRelayAccountProtocolsDerived`、`TestKiroResponseSideUnsupported`、`TestDuplicateRegisterPanics` |
| `internal/proto/request_test.go` | `TestValidateToolCallPairing`、`TestValidateToolCallMissingResult`、`TestValidateUnknownFieldsPreserved`、`TestValidateUnsupportedCapabilityRejected` |
| `internal/proto/error_test.go` | `TestErrorShapeOpenAI`、`TestErrorShapeAnthropic`、`TestErrorShapePlatform`、`Test413AnthropicShape`、`TestClientErrorRedaction` |
| `internal/proto/stream_test.go` | `TestStreamFrameDecodeSSE`、`TestStreamFrameEncodeAnthropic`、`TestStreamIdleTimeout`、`TestStreamCancelPropagation` |
| `internal/proto/adapters/openai_chat_test.go` | `TestParseChatRequest`、`TestEncodeChatResponse`、`TestChatStreamToolCall`、`TestChatJSONMode`、`TestChatMultiModal` |
| `internal/proto/adapters/openai_responses_test.go` | `TestParseResponsesRequest`、`TestResponsesToolItems` |
| `internal/proto/adapters/anthropic_test.go` | `TestParseAnthropicMessages`、`TestEncodeAnthropicResponse`、`TestAnthropicUpstreamNonStream`、`TestAnthropicUpstreamStream`、`TestAnthropic413Shape` |
| `internal/proto/adapters/relay_stream_test.go` | `TestQoderStreamGuardApplied`、`TestGeminiStreamClientProtocolConverted`、`TestDoubaoFrameDecode`、`TestPrivateStreamUsageSettled` |

### 6.2 集成测试

| 文件 | 用例 |
|---|---|
| `internal/httpsrv/pipeline_integration_test.go` | `TestPipelineChatToOpenAI`、`TestPipelineAnthropicToChat`、`TestPipelineResponsesToAnthropic`、`TestPipelineRequestIDHeaderAndColumn`、`TestPipelineAsyncLogNonBlocking`、`TestPipelineSettlementNotLost` |
| `internal/httpsrv/messages_parity_test.go` | `/v1/messages` 与 chat 的占位日志、Raw 重建、诊断袋、取消行为对齐 |

### 6.3 回归测试

- 现有 110 个测试全量通过：`go test ./...`。
- 旧转换函数对照测试：`TestLegacyVsAdapterAnthropicToChat`、`TestLegacyVsAdapterNormalizeNonStream`（切换完成后随旧函数一并删除）。
- 协议清单一致性：`TestNoHardcodedProtocolLists`（grep 断言旧 4 处不再出现字面量协议数组）。

### 6.4 压测 / 稳定性

- 流式首字节延迟：首帧 flush 延迟不随总输出长度增长（`go test -bench=BenchmarkStreamFirstByte`）。
- 客户端取消：断开后上游连接 100ms 内关闭（`TestCancelPropagationTiming`）。
- 并发流水线：`go test -race ./internal/proto/... ./internal/httpsrv/...` 无数据竞争。
- 长流空闲超时：mock 上游停发 70s 后按 `stream_idle` 断开并结算 usage。

### 6.5 验收清单

- [ ] 4 份协议清单消失，只剩注册表一份来源。
- [ ] `/v1/messages` 与 `/v1/chat/completions` 共用流水线，行为对称。
- [ ] kiro 在所有入口统一拒绝，文案与现有一致。
- [ ] Anthropic 上游响应侧（普通 + 流式）可用。
- [ ] 私有流受透支限额约束且正确转换客户端协议。
- [ ] 413 对 `/v1/messages` 返回 Anthropic 错误形状。
- [ ] 请求记录含 `request_id`，响应头回传 `X-Request-Id`。
- [ ] 工具调用、多模态、Usage 跨协议转换不丢字段；不支持能力明确报错。
- [ ] 全量 `go test ./...` 通过，`-race` 通过。
- [ ] 服务端编译通过并替换 `bin/` 二进制（按环境规则）。

---

## 7. 风险与回滚

| 风险 | 影响 | 缓解 | 回滚 |
|---|---|---|---|
| 适配器与旧转换行为不等价 | 客户端字段丢失/格式错 | 逐字段对照测试；先切 chat 再切 messages | `pipeline.enabled=false` 回旧路径 |
| 私有流迁入统一管道引入延迟 | 流式体验下降 | 首帧 flush 基准测试；私有适配器零拷贝解析 | 按协议单独回退开关 |
| 取消/超时配置不当误杀长请求 | 正常长流被断 | 默认值保守；超时分级可配；压测覆盖 | 调整配置或关闭对应超时层 |
| `request_id` 迁移失败 | 启动失败 | 幂等迁移 + 回滚 SQL；先备份 | 执行回滚 SQL |
| 循环依赖（proto↔app） | 无法编译 | `proto` 不 import `app`；凭据回调注入 | 调整注入方式 |
| 异步日志队列积压 | 内存增长 | 有界队列 + 丢弃计数指标 | 关闭异步、退回同步 |

---

## 8. 预计改动文件清单

**新增：**

- `internal/proto/request.go`、`response.go`、`stream.go`、`error.go`、`registry.go`、`validate.go`
- `internal/proto/adapters/openai_chat.go`、`openai_responses.go`、`anthropic.go`、`sse.go`、`relay_*.go`
- `internal/httpsrv/pipeline.go`
- `internal/app/pipeline.go`
- 测试文件见第 6 节
- 数据库迁移：新增 `request_id` 列

**修改：**

- `internal/app/upstream.go`（switch → 注册表）
- `internal/app/tiers.go`（`RelayProtocols` 派生）
- `internal/app/relaycron.go`（`relayAccountProtocols` 派生）
- `internal/app/credential_check.go`（查表分派）
- `internal/app/response_proto.go`（分派与 kiro 判定读注册表）
- `internal/app/response_normalize.go`（switch → 适配器）
- `internal/httpsrv/chat.go`（`/v1/messages` 并入流水线）
- `internal/httpsrv/httplimits.go`（413 形状按协议）
- 请求记录落库相关文件（写 `request_id`）

**删除（切换完成后）：**

- 被取代的旧转换函数与 `pipeline.enabled` 开关（不留失效标记）。

---

## 9. 完成定义（DoD）

1. 协议注册表成为唯一协议清单来源，旧 4 份手工列表已移除。
2. 所有入站端点与上游协议经统一流水线，`/v1/messages` 与 chat 行为对称。
3. 内部请求/响应/流式/错误/Usage 结构落地，协议差异全部收敛在适配器内。
4. 审计问题 A1–A9 全部关闭并有对应测试。
5. 第 6 节全部测试通过（含 `-race`），现有 110 个测试无回归。
6. 服务端编译通过，源码与 `bin/` 二进制一致提交。
7. 文档与知识库同步（新增模块说明、协议注册方式）。
