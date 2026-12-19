// 内容库读路径的骨架合成测试（2026-12-06 事故后补）。
//
// ## 为什么必须有这组测试
//
// 事故是两件事叠加：一条 body="b" 的测试写入把首页钉死，
// 以及库里缺 script 导致线上区块静默不工作。两者都不报错，只能靠断言钉住。
//
// 锁住的不变式：
//   1. 文件里的 script/link 全部出现在输出里，且**顺序不变**
//   2. 库里的正文出现在输出里（内容层跟着数据库走）
//   3. 同一资源不重复加载
//   4. 合成失败时退回库正文，绝不输出半截页面
package httpsrv

import (
	"strings"
	"testing"
)

// testShell 模拟真实页面：head 一个 script，body 内三个 script 夹着正文
const testShell = `<html><head>` +
	`<script src="/static/js/a.js?v=1"></script>` +
	`</head><body class="x">` +
	`<div id="nav"></div>` +
	`<script src="/static/js/b.js?v=1"></script>` +
	`<h1>旧标题</h1>` +
	`<script src="/static/js/c.js?v=1"></script>` +
	`<p>旧正文</p>` +
	`</body></html>`

// TestMergeKeepsBodyScripts 正文替换时，body 内的 script 必须全部保留
//
// 这是最关键的一条：实测 body 内挂了 574 个 script，
// 粗暴替换整个 body 会把它们全丢掉，页面能打开但功能全废。
func TestMergeKeepsBodyScripts(t *testing.T) {
	out := mergeContentBody(testShell, `<html><body><h1>新标题</h1></body></html>`)
	for _, want := range []string{"/static/js/a.js?v=1", "/static/js/b.js?v=1", "/static/js/c.js?v=1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("script %s 丢了：%s", want, out)
		}
	}
	if !strings.Contains(out, `<h1>新标题</h1>`) {
		t.Fatalf("库里的正文没进输出：%s", out)
	}
	if strings.Contains(out, "旧标题") || strings.Contains(out, "旧正文") {
		t.Fatalf("文件旧正文没被替换：%s", out)
	}
}

// TestMergeKeepsScriptOrder script 的相对顺序不能变
//
// 实测踩过：把 script 集中提到 body 开头，字节数一样但依赖顺序变了，
// 页面行为随之改变——这类问题不会报错，只会「某个功能莫名其妙不工作」。
func TestMergeKeepsScriptOrder(t *testing.T) {
	out := mergeContentBody(testShell, `<html><body>正文</body></html>`)
	ia := strings.Index(out, "a.js")
	ib := strings.Index(out, "b.js")
	ic := strings.Index(out, "c.js")
	if !(ia < ib && ib < ic) {
		t.Fatalf("script 顺序被打乱：a=%d b=%d c=%d\n%s", ia, ib, ic, out)
	}
}

// TestMergeKeepsFileScriptsWhenDbLacksThem 库缺 script 时以文件为准
//
// 这正是 user/shop.html / yqapi/settings.html 线上缺功能的场景。
func TestMergeKeepsFileScriptsWhenDbLacksThem(t *testing.T) {
	out := mergeContentBody(testShell, `<html><body>正文</body></html>`)
	if !strings.Contains(out, "/static/js/b.js?v=1") {
		t.Fatalf("库里缺 script 时，文件骨架必须补上：%s", out)
	}
}

// TestMergeKeepsBodyAttr 文件 body 上的属性不能被丢
//
// 前端大量用 body 上的标记决定渲染分支（如 data-sidebar="admin"）。
func TestMergeKeepsBodyAttr(t *testing.T) {
	out := mergeContentBody(testShell, `<html><body>正文</body></html>`)
	if !strings.Contains(out, `<body class="x">`) {
		t.Fatalf("文件 body 属性丢了：%s", out)
	}
}

// TestMergeKeepsDbScripts 管理员在正文里加的 script 也要保留
func TestMergeKeepsDbScripts(t *testing.T) {
	db := `<html><body><script src="/static/js/extra.js"></script><p>正文</p></body></html>`
	out := mergeContentBody(testShell, db)
	if !strings.Contains(out, "/static/js/extra.js") {
		t.Fatalf("库正文里的 script 被丢了：%s", out)
	}
}

// TestMergeNoDuplicateAssets 同一资源不重复加载
//
// 按去掉查询串的路径去重：同一资源带不同 ?v= 是同一资源的两个版本，
// 重复加载会让脚本执行两次。
func TestMergeNoDuplicateAssets(t *testing.T) {
	db := `<html><body><script src="/static/js/b.js?v=999"></script><p>正文</p></body></html>`
	out := mergeContentBody(testShell, db)
	if n := strings.Count(out, "/static/js/b.js"); n != 1 {
		t.Fatalf("同一资源被加载了 %d 次：%s", n, out)
	}
	if !strings.Contains(out, "/static/js/b.js?v=1") {
		t.Fatalf("应以文件的版本号为准：%s", out)
	}
}

// TestMergeFallsBackToDbBody 文件骨架定位不到时退回库正文
func TestMergeFallsBackToDbBody(t *testing.T) {
	dbBody := `<html><body>正文</body></html>`
	if out := mergeContentBody("no body tag here", dbBody); out != dbBody {
		t.Fatalf("定位失败时应退回库正文，实际：%s", out)
	}
}

// TestMergeKeepsScriptInPlace 夹在正文之间的 script 必须留在原位
//
// 2026-12-19 文档中心事故：接入方式 / 平台特性靠 document.write 在所在位置
// 生成内容，被挪到末尾后整段内容堆到了页脚下面。
func TestMergeKeepsScriptInPlace(t *testing.T) {
	db := `<html><body><div id="nav"></div><script src="/static/js/b.js?v=2"></script><h1>新标题</h1><script src="/static/js/c.js?v=2"></script><p>新正文</p></body></html>`
	out := mergeContentBody(testShell, db)
	ib := strings.Index(out, "b.js")
	ic := strings.Index(out, "c.js")
	iTitle := strings.Index(out, "新标题")
	iBody := strings.Index(out, "新正文")
	if !(ib < iTitle && iTitle < ic && ic < iBody) {
		t.Fatalf("script 位置没保住：b=%d 标题=%d c=%d 正文=%d\n%s", ib, iTitle, ic, iBody, out)
	}
	if strings.Contains(out, "v=2") {
		t.Fatalf("版本号应以文件为准：%s", out)
	}
}

// TestBodyInnerPlainFragment 后台只存正文片段时整段当正文
func TestBodyInnerPlainFragment(t *testing.T) {
	inner, ok := bodyInner("只是一段文字")
	if ok {
		t.Fatal("没有 body 标记时不该报告定位成功")
	}
	if inner != "只是一段文字" {
		t.Fatalf("无 body 标记时整段应是正文，实际：%q", inner)
	}
}

// TestAssetRef 属性提取要覆盖三种引号写法
func TestAssetRef(t *testing.T) {
	cases := []struct{ tag, want string }{
		{`<script src="/a.js?v=1"></script>`, "/a.js?v=1"},
		{`<link rel="stylesheet" href='/b.css'>`, "/b.css"},
		{`<script src=/c.js></script>`, "/c.js"},
		{`<script>var x=1</script>`, ""},
	}
	for _, c := range cases {
		if got := assetRef(c.tag); got != c.want {
			t.Fatalf("assetRef(%q) = %q，期望 %q", c.tag, got, c.want)
		}
	}
}

// TestPageETagIncludesBody 正文变了 ETag 必须变（防手工改库不改 version）
func TestPageETagIncludesBody(t *testing.T) {
	if pageETag(1, "a") == pageETag(1, "b") {
		t.Fatal("正文不同但 ETag 相同，用户永远看不到新内容")
	}
}
