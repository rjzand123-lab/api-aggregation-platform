// 协议注册表：能力矩阵单一来源，RelayProtocols/RelayAccountProtocols/ResponseSideUnsupported 均由注册表派生。
package proto

import "strings"

// Capability 协议能力矩阵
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

// ProtocolDesc 协议描述符
type ProtocolDesc struct {
	Name        string // 规范名，小写
	Aliases     []string
	Client      bool // 可作为入站协议
	Capability  Capability
	NewUpstream func() UpstreamAdapter // 可选，nil 表示仅入站
	NewInbound  func() InboundAdapter  // 可选，nil 表示仅上游
}

type registryEntry struct {
	desc ProtocolDesc
}

var (
	registry      []registryEntry
	registryIndex = map[string]int{} // 规范名与别名（小写）→ registry 下标
)

// Register 注册协议描述符；同名或别名冲突直接 panic
func Register(d ProtocolDesc) {
	d.Name = strings.ToLower(strings.TrimSpace(d.Name))
	if d.Name == "" {
		panic("proto: Register 需要非空协议名")
	}
	if _, ok := registryIndex[d.Name]; ok {
		panic("proto: 重复注册协议 " + d.Name)
	}
	for _, a := range d.Aliases {
		al := strings.ToLower(strings.TrimSpace(a))
		if al == "" {
			continue
		}
		if _, ok := registryIndex[al]; ok {
			panic("proto: 别名冲突 " + al)
		}
	}
	idx := len(registry)
	registry = append(registry, registryEntry{desc: d})
	registryIndex[d.Name] = idx
	for _, a := range d.Aliases {
		if al := strings.ToLower(strings.TrimSpace(a)); al != "" {
			registryIndex[al] = idx
		}
	}
}

// Lookup 按规范名或别名查找（大小写不敏感），返回副本
func Lookup(name string) (ProtocolDesc, bool) {
	idx, ok := registryIndex[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return ProtocolDesc{}, false
	}
	return cloneDesc(registry[idx].desc), true
}

// All 返回全部协议描述符副本（按注册顺序）
func All() []ProtocolDesc {
	out := make([]ProtocolDesc, 0, len(registry))
	for _, e := range registry {
		out = append(out, cloneDesc(e.desc))
	}
	return out
}

// cloneDesc 浅拷贝并复制切片/映射，避免调用方改动污染注册表
func cloneDesc(d ProtocolDesc) ProtocolDesc {
	if d.Aliases != nil {
		d.Aliases = append([]string(nil), d.Aliases...)
	}
	return d
}

// RelayProtocols 反代协议集合，由注册表派生
func RelayProtocols() map[string]bool {
	out := map[string]bool{}
	for _, e := range registry {
		if e.desc.Capability.Relay {
			out[e.desc.Name] = true
		}
	}
	return out
}

// RelayAccountProtocols 支持账号视图的反代协议清单，由注册表派生（按注册顺序）
func RelayAccountProtocols() []string {
	var out []string
	for _, e := range registry {
		if e.desc.Capability.Relay && e.desc.Capability.AccountView {
			out = append(out, e.desc.Name)
		}
	}
	return out
}

// ResponseSideUnsupported 已注册的上游协议且声明无响应侧转换时返回 true；未注册或入站协议返回 false
func ResponseSideUnsupported(protocol string) bool {
	d, ok := Lookup(protocol)
	if !ok || d.Client {
		return false
	}
	return !d.Capability.ResponseSide
}

// relayBase 反代协议的公共能力位（请求侧/响应侧/流式/工具/多模态/反代）
func relayBase(accountView bool) Capability {
	return Capability{
		RequestSide:  true,
		ResponseSide: true,
		Stream:       true,
		Tools:        true,
		MultiModal:   true,
		AccountView:  accountView,
		Relay:        true,
	}
}

// registerBuiltin 注册内置协议描述符；init 顺序保证包初始化后注册表即刻可用
func registerBuiltin() {
	// 上游/渠道协议：顺序即 RelayAccountProtocols 输出顺序 trae→workbuddy→qoder→doubao
	Register(ProtocolDesc{Name: "openai", Capability: Capability{
		RequestSide: true, ResponseSide: true, Stream: true, Tools: true, MultiModal: true,
	}})
	Register(ProtocolDesc{Name: "anthropic", Capability: Capability{
		RequestSide: true, ResponseSide: true, Stream: true, Tools: true, MultiModal: true,
	}})
	Register(ProtocolDesc{Name: "trae", Capability: relayBase(true)})
	Register(ProtocolDesc{Name: "workbuddy", Capability: relayBase(true)})
	Register(ProtocolDesc{Name: "qoder", Capability: relayBase(true)})
	Register(ProtocolDesc{Name: "doubao", Capability: relayBase(true)})
	Register(ProtocolDesc{Name: "kiro", Capability: Capability{
		RequestSide: true, ResponseSide: false, Stream: true, Tools: true, MultiModal: true, Relay: true,
	}})
	Register(ProtocolDesc{Name: "gemini-cli", Capability: Capability{
		RequestSide: true, ResponseSide: true, Stream: true, Tools: true, MultiModal: true,
		PrivateFrame: true, Relay: true,
	}})
	Register(ProtocolDesc{Name: "qwen-code", Capability: relayBase(false)})
	Register(ProtocolDesc{Name: "iflow", Capability: relayBase(false)})
	Register(ProtocolDesc{Name: "alipay", Capability: Capability{
		RequestSide: true, ResponseSide: true, Stream: true, Tools: true, MultiModal: false,
	}})
	// 入站客户端协议
	Register(ProtocolDesc{Name: "openai-chat", Client: true, Capability: Capability{
		Stream: true, Tools: true, MultiModal: true,
	}})
	Register(ProtocolDesc{Name: "openai-responses", Client: true, Capability: Capability{
		Stream: true, Tools: true, MultiModal: true,
	}})
	Register(ProtocolDesc{Name: "anthropic-messages", Client: true, Capability: Capability{
		Stream: true, Tools: true, MultiModal: true,
	}})
}

func init() {
	registerBuiltin()
}
