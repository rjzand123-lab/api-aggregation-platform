// 全站字号 / 行距的分组档位：把「内容区 / 导航栏 / 标题」三组字号与「行距」
// 拆成**互相独立**的四项设置，最终收敛到一个动态样式表 /ui-scale.css。
//
// ## 为什么从「一张 4 档总表」改成「四组独立档位」
//
// 上一版只有 ui_font_scale 一个总开关，同时决定 4 个字号变量。管理员反馈
// 「导航栏想放大一号，但正文不能跟着变大」「小过头了，之前那个导航栏又过大」——
// 说明这几个量在观感上不是一回事：导航栏是 13~16px 的单行文字，放大 1px 就
// 明显；正文放大 1px 会连带换行位置、卡片高度全变。总开关无论放哪一档都会
// 有一半人觉得不对，所以必须分组。分组后每组各有一张自己的档位表，
// 未知值只影响自己那一组，不会把别的组一起带回默认。
//
// ## 为什么是「读不到新 key 才回退旧 key」
//
// 线上库里可能已经有上一轮写入的 ui_font_scale（值 small/standard/...）。
// 升级后若直接忽略它，管理员打开页面会看到字号莫名变回默认——像是配置丢了。
// 因此内容区/标题两组在**自己那个 key 不存在**时，沿用旧值（两张表的 key
// 集合完全相同，可以直接套用）；导航栏是这一轮新加的维度，旧值里没有对应
// 信息，只能用它自己的默认档 medium。管理员只要在新界面点过一次保存，
// 新 key 就存在了，旧值从此不再参与——不需要迁移脚本，也不会覆盖旧值
// （旧行留着无害，回滚旧版本时还能用）。
package httpsrv

// 设置 key。四组各自独立，互不覆盖。
const (
	uiFontContentKey = "ui_font_content" // 内容区正文字号 --fs-1
	uiFontNavKey     = "ui_font_nav"     // 导航栏字号 --fs-nav
	uiFontHeadingKey = "ui_font_heading" // 三级标题字号 --fs-2/3/4
	uiLineHeightKey  = "ui_line_height"  // 密集内容的行距 --lh-body
	// uiFontLegacyKey 上一版的唯一总开关，只读不写：仅用于新 key 缺失时回退。
	uiFontLegacyKey = "ui_font_scale"
)

// uiScaleOption 一组里的一个档位。
type uiScaleOption struct {
	Key   string   // 存进 settings 的取值
	Label string   // 设置页显示的名字
	Px    []string // 该档位下各 CSS 变量的取值，顺序与 uiScaleGroup.Vars 一一对应
}

// uiScaleGroup 一组互相独立的档位。
//
// 顺序即设置页小节的展示顺序，后端是唯一权威：选项文案与 px 全部从这里出，
// 前端不硬编码——否则加一档要改两处，漏改就是「选了但没有这一项」。
type uiScaleGroup struct {
	Key     string          // settings 里的 key
	Field   string          // API 返回给前端的字段名（去掉 ui_ 前缀）
	Name    string          // 设置页小节标题
	Vars    []string        // 控制的 CSS 变量名（不含 --）
	Default string          // 默认档
	Legacy  bool            // 旧 ui_font_scale 的值能否直接套到本组
	Opts    []uiScaleOption // 由小到大
}

// uiScaleGroups 四组档位。
//
// 内容区 11~14px：相邻档差 1px。正文每行 40~60 个汉字，1px 足以改变一屏能放下
// 几行，再大就进入「看着像放大镜」的区间。
// 导航栏 12~16px：档差 1~2px，因为它只有一行字、没有换行成本，放大一号的
// 视觉收益最直接（这也是用户这次提的原始诉求）。
// 标题 14/17/20 ~ 19/24/30：三级同表缩放，保持「卡片标题 < 页面标题」的层级差
// 不被压平——分开调最容易出现标题比正文还小。
// 行距 1.45~1.8：只作用于表格/日志/表单这类密集容器（见 ui-scale-css.go），
// 全站 body 不套——卡片正文和说明文字用宽松行距更易读，套紧了反而挤。
var uiScaleGroups = []uiScaleGroup{
	{
		Key: uiFontContentKey, Field: "font_content", Name: "内容区字号",
		// 默认取「紧凑」11px 而不是「小」12px：表格/日志/表单是每屏信息量最大的
		// 区域，12px 在手机与笔记本上都被反馈「看着头痛」。标题不动（仍是 small），
		// 所以视觉上是「标题清楚、内容变密」，而不是整体缩一圈。
		Vars: []string{"fs-1"}, Default: "compact", Legacy: true,
		Opts: []uiScaleOption{
			{"compact", "紧凑", []string{"11px"}},
			{"small", "小", []string{"12px"}},
			{"standard", "标准", []string{"13px"}},
			{"large", "大", []string{"14px"}},
		},
	},
	{
		Key: uiFontNavKey, Field: "font_nav", Name: "导航栏字号",
		Vars: []string{"fs-nav"}, Default: "medium",
		Opts: []uiScaleOption{
			{"small", "小", []string{"12px"}},
			{"medium", "中", []string{"14px"}},
			{"large", "大", []string{"15px"}},
			{"xlarge", "特大", []string{"16px"}},
		},
	},
	{
		Key: uiFontHeadingKey, Field: "font_heading", Name: "标题字号",
		Vars: []string{"fs-2", "fs-3", "fs-4"}, Default: "small", Legacy: true,
		Opts: []uiScaleOption{
			{"compact", "紧凑", []string{"14px", "17px", "20px"}},
			{"small", "小", []string{"15px", "18px", "22px"}},
			{"standard", "标准", []string{"17px", "21px", "26px"}},
			{"large", "大", []string{"19px", "24px", "30px"}},
		},
	},
	{
		Key: uiLineHeightKey, Field: "line_height", Name: "行距",
		Vars: []string{"lh-body"}, Default: "normal",
		Opts: []uiScaleOption{
			{"tight", "紧凑", []string{"1.45"}},
			{"normal", "标准", []string{"1.65"}},
			{"loose", "宽松", []string{"1.8"}},
		},
	},
}

// uiScaleFind 按 key 找一组；找不到返回 nil（调用方都在包内，key 来自常量）。
func uiScaleFindGroup(key string) *uiScaleGroup {
	for i := range uiScaleGroups {
		if uiScaleGroups[i].Key == key {
			return &uiScaleGroups[i]
		}
	}
	return nil
}

// option 在本组里按 key 找档位。
func (g *uiScaleGroup) option(key string) (uiScaleOption, bool) {
	for _, o := range g.Opts {
		if o.Key == key {
			return o, true
		}
	}
	return uiScaleOption{}, false
}

// settingGetter 读一个设置项，读不到回 def。生产实现就是 App.SettingGet；
// 抽成函数类型是为了让「四组各自回落 / 旧 key 兼容」这套判定能脱离数据库单测
// （App 的 l1 缓存与 DB 都是包内私有字段，测试里造不出带值的实例）。
type settingGetter func(key, def string) string

// resolve 算出一组**实际生效**的档位 key。
//
// 三段逻辑，顺序不能换：
//  1. 新 key 有值 → 白名单校验，合法就用它（非法值回落到默认档）；
//  2. 新 key 没有值、且本组允许继承旧值、旧值又是本组合法的档位 → 用旧值；
//  3. 其余一律用默认档。
//
// 为什么非法值静默回落而不是报错：这是 CSS 路由，报错只能回 404/500，
// 结果是页面彻底没有 --fs-* 变量、所有字号退回各文件里的兜底值——比「按默认档
// 渲染」更难排查（管理员会以为设置项坏了）。设置页读接口走同一个函数，
// 所以单选框显示的就是这里算出来的值，不会出现「一个都没选中」。
func uiScaleResolve(g *uiScaleGroup, get settingGetter) string {
	if v := get(g.Key, ""); v != "" {
		if _, ok := g.option(v); ok {
			return v
		}
		return g.Default
	}
	if g.Legacy {
		if old := get(uiFontLegacyKey, ""); old != "" {
			if _, ok := g.option(old); ok {
				return old
			}
		}
	}
	return g.Default
}

// uiScaleEffective 四组各自的生效档位，key 是 group.Field。
func uiScaleEffective(get settingGetter) map[string]string {
	out := make(map[string]string, len(uiScaleGroups))
	for i := range uiScaleGroups {
		g := &uiScaleGroups[i]
		out[g.Field] = uiScaleResolve(g, get)
	}
	return out
}

// settingsGetter 把 App.SettingGet 绑成 settingGetter（nil App 时回 def，
// 与 SettingGet 在 l1/DB 未就绪时的行为一致，供最小 App 的单测复用）。
func (s *Server) settingsGetter() settingGetter {
	return func(key, def string) string {
		if s == nil || s.App == nil {
			return def
		}
		return s.App.SettingGet(key, def)
	}
}
