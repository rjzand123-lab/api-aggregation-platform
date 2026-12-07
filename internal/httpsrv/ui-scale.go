// 全站字号档位：把 4 级字号（正文 / 小标题 / 卡片标题 / 页面标题）的实际取值
// 收敛到**一个**动态样式表 /ui-scale.css，取值来自系统设置 ui_font_scale。
//
// 为什么用动态 CSS 而不是每页内联 style：
//
//	各 CSS 里的 font-size 已改成 var(--fs-1, 12px) 这类带兜底的写法，兜底值只是
//	「历史默认」，真正的取值必须由单一来源注入。写进 40 个 HTML 等于 40 处重复，
//	管理员改一次字号要改 40 个文件，漏一个就是「有的页面大、有的页面小」；
//	动态样式表只有一个来源，改一次全站生效。
//
// 为什么路由必须注册在静态处理器**之前**（见 server.go 的 mux）：
//
//	"/" 交给 staticHandler 托管磁盘文件，而 /ui-scale.css 在磁盘上并不存在。
//	net/http 的 mux 按「最长匹配模式」选处理器，/ui-scale.css 与 "/" 两个模式
//	都会匹配这个路径，此时先注册者优先——若把本路由写在 mux.Handle("/", ...) 之后，
//	请求会被静态处理器接走并当成不存在的文件回 404，前端拿不到任何变量，
//	所有 var(--fs-*) 退回兜底值，表现为「设置项改了没反应」。
package httpsrv

import (
	"io"
	"net/http"
)

// uiFontScaleDefault 默认档位。与前端、设置页三处的默认值必须一致：
// 用户反馈「字体大了」，所以默认从标准档（13/17/21/26）落到小档（12/15/18/22）。
const uiFontScaleDefault = "small"

// uiFontScaleSpec 一个字号档位：4 级字号的取值 + 设置页展示用的名字。
//
// 顺序即设置页单选卡的展示顺序（由小到大），后端是唯一权威，
// 前端不硬编码这张表——否则加一个档位要改两处，漏改就是「选了但没有这项」。
type uiFontScaleSpec struct {
	Key   string    // settings.ui_font_scale 的取值
	Label string    // 设置页显示的名字
	FS    [4]string // --fs-1..4（正文 / 小标题 / 卡片标题 / 页面标题）
}

// uiFontScaleSpecs 四个档位。
//
// 标准档（13/17/21/26）就是「全站字号收敛成 4 级」时用的那一套原值，
// 保留它是为了让管理员能一键回到收敛当时的观感；其余三档按比例收放，
// 相邻档之间正文差 1px、大标题差 2~4px，切换时能明显看出来但不突兀。
var uiFontScaleSpecs = []uiFontScaleSpec{
	{"compact", "紧凑", [4]string{"11px", "14px", "17px", "20px"}},
	{"small", "小", [4]string{"12px", "15px", "18px", "22px"}},
	{"standard", "标准", [4]string{"13px", "17px", "21px", "26px"}},
	{"large", "大", [4]string{"14px", "19px", "24px", "30px"}},
}

// uiFontScaleFind 按 key 找档位；未知值（手改库、历史脏值、空串）一律回落到默认档。
//
// 为什么静默回落而不是报错：这是 CSS 路由，报错只能回 404 或 500，
// 结果是页面彻底没有 --fs-* 变量，所有字号退回各文件里的兜底值——比
// 「按默认档渲染」更难排查（管理员会以为设置项坏了）。
func uiFontScaleFind(key string) uiFontScaleSpec {
	for _, spec := range uiFontScaleSpecs {
		if spec.Key == key {
			return spec
		}
	}
	for _, spec := range uiFontScaleSpecs {
		if spec.Key == uiFontScaleDefault {
			return spec
		}
	}
	return uiFontScaleSpecs[0]
}

// uiScaleCSS 生成 :root 变量块（70 字节左右，不含换行）。
func uiScaleCSS(scale string) string {
	spec := uiFontScaleFind(scale)
	return ":root{--fs-1:" + spec.FS[0] + ";--fs-2:" + spec.FS[1] +
		";--fs-3:" + spec.FS[2] + ";--fs-4:" + spec.FS[3] + "}"
}

// handleUIScaleCSS 输出 /ui-scale.css。
func (s *Server) handleUIScaleCSS(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/css; charset=utf-8")
	// no-cache 不是「不缓存」：允许浏览器存，但每次使用前必须回源校验
	// （未修改时回 304，几乎零开销）。管理员改了档位要立刻全站生效，
	// 长缓存会让一部分用户停留在旧字号上，且现象只在部分人身上出现，很难排查。
	h.Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, uiScaleCSS(s.App.SettingGet("ui_font_scale", uiFontScaleDefault)))
}
