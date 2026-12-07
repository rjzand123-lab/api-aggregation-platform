// /ui-scale.css 的实际输出：把四组档位拼成一个 :root 变量块。
//
// ## 为什么用动态 CSS 而不是每页内联 style
//
// 各 CSS 里的 font-size 已改成 var(--fs-1, 12px) 这类带兜底的写法，兜底值只是
// 「历史默认」，真正的取值必须由单一来源注入。写进 40 个 HTML 等于 40 处重复，
// 管理员改一次字号要改 40 个文件，漏一个就是「有的页面大、有的页面小」；
// 动态样式表只有一个来源，改一次全站生效。
//
// ## 为什么路由必须注册在静态处理器**之前**（见 server.go 的 mux）
//
// "/" 交给 staticHandler 托管磁盘文件，而 /ui-scale.css 在磁盘上并不存在。
// net/http 的 mux 按「最长匹配模式」选处理器，/ui-scale.css 与 "/" 两个模式
// 都会匹配这个路径，此时先注册者优先——若把本路由写在 mux.Handle("/", ...) 之后，
// 请求会被静态处理器接走并当成不存在的文件回 404，前端拿不到任何变量，
// 所有 var(--fs-*) 退回兜底值，表现为「设置项改了没反应」。
//
// ## 为什么 --fs-nav 与 --lh-body 一定要输出
//
// 导航栏样式（并行改动）用的是 var(--fs-nav, 14px)，密集容器用的是
// var(--lh-body, 1.65)。这两个变量此前**不存在**，只有兜底值在生效：
// 只要这里漏输出其中一个，那一项设置就是「保存成功但永远没变化」，
// 而页面上又看不出异常（兜底值本身就是合理的），是最难发现的一类失效。
//
// ## 为什么行距不在这个文件里"改规则"，而是另发一个 /ui-dense.css
//
// 行距要落到「表格 / 日志 / 表单」这些具体容器上，而它们的 line-height 分散在
// static/css 下十几个文件里。直接在那些文件里逐条改成 var(--lh-body, 1.65) 有两个
// 问题：① 同一类容器散落十几处，漏一处就是「有的表格跟着变、有的不变」；
// ② 那些文件正在被并行任务改动，逐条改必然冲突。
// 因此改为**追加一个最后加载的小样式表**：只列密集容器的选择器，统一吃 --lh-body。
// 后加载 + 同特异性即覆盖，且改动面收敛在一个文件里（见 ui-dense-css.go）。
// 反过来，全站 body 的 line-height（admin-theme.css 的 1.65）**故意不动**：
// 卡片正文、说明文字用宽松行距更易读，套紧反而挤——这正是用户反馈"看着头痛"的
// 另一半原因，不能一刀切。
package httpsrv

import (
	"io"
	"net/http"
	"strings"
)

// uiScaleVarOrder 变量在输出里的固定顺序。
//
// 为什么不直接按 uiScaleGroups 的顺序输出：设置页的小节顺序按「正文 → 导航 →
// 标题 → 行距」排（观感上从最常见的调起），但样式表里的顺序按字号层级
// （fs-1..fs-4 连在一起、再加导航与行距）更符合读 CSS 的习惯，也便于人工
// 对比「这一版和上一版差在哪」。两者是不同用途，各自固定，不互相迁就。
var uiScaleVarOrder = []string{"fs-1", "fs-2", "fs-3", "fs-4", "fs-nav", "lh-body"}

// uiScaleCSS 生成 :root 变量块。变量顺序固定，便于人工比对与测试断言。
func uiScaleCSS(get settingGetter) string {
	// 先按组算好每个变量的取值，再按 uiScaleVarOrder 顺序拼：
	// 两段分开，是为了让「哪一组缺变量」与「输出顺序」互不干扰。
	vals := make(map[string]string, len(uiScaleVarOrder))
	for i := range uiScaleGroups {
		g := &uiScaleGroups[i]
		opt, ok := g.option(uiScaleResolve(g, get))
		if !ok {
			continue // 理论不可达：resolve 已保证落在本组白名单内
		}
		for j, name := range g.Vars {
			if j >= len(opt.Px) {
				break // 表写错时宁可少输出一个变量，也不要写出空值把兜底顶掉
			}
			vals[name] = opt.Px[j]
		}
	}
	var b strings.Builder
	b.WriteString(":root{")
	first := true
	for _, name := range uiScaleVarOrder {
		v, ok := vals[name]
		if !ok {
			continue
		}
		if !first {
			b.WriteString(";")
		}
		first = false
		b.WriteString("--" + name + ":" + v)
	}
	b.WriteString("}")
	return b.String()
}

// uiDenseCSS 密集内容容器的行距规则，与 :root 变量块一起从 /ui-scale.css 发出。
//
// ## 为什么是「另起一组选择器」而不是改各 CSS 里的 line-height
//
// 行距要落到表格 / 日志 / 表单上，而这些容器的 line-height 分散在 static/css 下
// 十几个文件里（且多数根本没写，是从 body 的 1.65 继承来的）。逐条去改有三个问题：
//  1. 同一类容器散落十几处，漏一处就是「有的表格跟着变、有的不变」，很难发现；
//  2. 那些文件正被并行任务改动，逐条改必然冲突；
//  3. 改错对象就会把说明文字一起套紧——那正是用户说的「看着头痛」的另一半原因。
//
// 所以这里**只列密集数据展示的容器**，统一吃 --lh-body；说明性文字（卡片正文、
// .hint、.notice、段落）一个都不在列表里，仍用各文件原有的宽松行距。
//
// ## 为什么可以写在 /ui-scale.css 里（它是最先加载的样式表）
//
// 绝大多数密集容器（table 系列）本来就没写过 line-height，是从 body 继承的；
// 给它们补一条直接规则即生效，与加载顺序无关。只有 textarea 例外：三个文件里
// 各自写死了 1.6 / 1.65，且其中一个选择器（.modal-src .fld textarea）特异性
// 比这里高，后加载者会赢——所以那一组带 !important。项目里 !important 很少用，
// 这里必须用：管理员调的行距若被某个写死的局部值压住，设置项就成了摆设。
const uiDenseCSS = `
/* ---------- 密集内容：行距（由设置 ui_line_height 决定） ---------- */
/* 表格：管理端列表、订单、价格、日志明细、额度包对照表、文档价目表都是同一类
   高密度数字/文本，行距直接决定一屏能扫多少行。 */
table { line-height: var(--lh-body, 1.65); }
/* 多行输入：源码/JSON/备注在这里逐行读，行距太挤会串行。 */
textarea { line-height: var(--lh-body, 1.65) !important; }
`

// handleUIScaleCSS 输出 /ui-scale.css。
func (s *Server) handleUIScaleCSS(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/css; charset=utf-8")
	// no-cache 不是「不缓存」：允许浏览器存，但每次使用前必须回源校验
	// （未修改时回 304，几乎零开销）。管理员改了档位要立刻全站生效，
	// 长缓存会让一部分用户停留在旧字号上，且现象只在部分人身上出现，很难排查。
	h.Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, uiScaleCSS(s.settingsGetter())+uiDenseCSS)
}
