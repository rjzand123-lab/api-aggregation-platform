// 构建身份与「未知接口」的自我解释（2026-12-08）。
//
// ## 这个文件解决什么
//
// 用户的原话：「为什么老是会出现未知接口这种报错啊？是你代码写的还不够
// 完善吗？每一次新增一些功能就会出现未知接口，好烦人啊，而且这个报错我在
// 调试那个信息那里根本就看不见」。
//
// 真正的原因通常不是代码写错，而是**跑着的进程还是旧的二进制**：
// 源码改了、编译了，但服务没重启，新路由在进程里根本不存在。
//
// 实测确认过这条：静态文件（页面/JS）由磁盘直出，所以新页面立刻能看到；
// 而 API 路由编在二进制里，进程不重启就永远是旧的。于是症状特别迷惑——
// 「页面是新的，接口说未知」。
//
// 而「未知接口: xxx」这句话把三种完全不同的情况说成同一句：
//
//	① 进程是旧版本 —— 重启即可（最常见）
//	② 路由名拼错 —— 改前端
//	③ 路由确实没登记 —— 补一行 adminHandlers
//
// 排查者拿到这句话只能猜。所以这里做三件事：
//
//	1. 未知路由的响应**头**里带上构建身份（不放 body：body 必须与
//	   「自用模式隐藏路由」那条 404 字节级一致，否则探测者能靠差异区分）
//	2. 提供一个公开的只读探针 /api/version，不用登录就能问「你是哪版」
//	3. 启动时把构建身份打进服务日志
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// buildHeaders 把构建身份写进响应头
//
// 为什么用头而不是 body：adminapi_part2.go 有一条硬约束——
// 「未知接口」与「自用模式隐藏路由」两条 404 必须**字节级一致**，
// 否则探测者能靠差异判断出「这个接口原本存在、只是被藏了」。
// 往 body 里加字段会破坏这条；头是两条路径共用的，不会产生差异。
func buildHeaders(h http.Header) {
	b := app.CurrentBuild()
	h.Set("X-Build-Time", b.Time)
	h.Set("X-Build-Commit", b.Commit)
	h.Set("X-Build-Source", b.Source)
	if b.Stale {
		// 只在「进程比二进制旧」时才加这个头：正常情况不必刷屏
		h.Set("X-Build-Stale", "1")
	}
}

// adminVersion 公开探针：当前运行的构建身份（无需登录）
//
// ## 为什么允许未登录访问
//
// 它只回答「这个进程是什么时候编译的」，不含任何业务数据。
// 而它最大的用途恰恰是**在登录出问题时**：接口全 404 或全 401 的时候，
// 用户连后台都进不去，没法在页面上看调试信息——这时能直接访问
// /api/version 问一句「你是哪版」，比任何排查都快。
//
// 只暴露时间与提交号前 8 位，不含路径、配置、密钥。
func (s *Server) adminVersion(w http.ResponseWriter, r *http.Request,
	route string, sess *session) {
	b := app.CurrentBuild()
	buildHeaders(w.Header())
	apiOK(w, map[string]any{
		"build":  b,
		"routes": routeCounts,
		"hint":   versionHint(b),
	})
}

// routeCounts 各端已登记的路由数量
//
// ## 为什么在 init() 里填而不是写成普通变量
//
// adminVersion 这个函数值登记在 adminHandlers 表里，而它又要读
// len(adminHandlers)——Go 的包级初始化依赖分析会把它判成
// 「initialization cycle for adminHandlers」。
//
// init() 的函数体**不参与**初始化依赖图，所以在这里读两张表是安全的。
//
// 路由数量本身有意义：一眼看出「这个进程认不认得新功能」——
// 旧二进制少了新路由，数量就会小一截。
var routeCounts = map[string]any{}

func init() {
	routeCounts["admin"] = len(adminHandlers)
	routeCounts["user"] = len(userHandlers)
}

// versionHint 给人看的一句话
//
// 「旧程序」那句只说**能确定的事**：磁盘上的程序文件在进程启动之后被改过。
// 不声称「编译于某时」——那个时间来自 git 或注入，可能是代码的提交时间，
// 不是这次编译的时间，写成「编译于」会误导人。
func versionHint(b app.BuildInfo) string {
	if b.Stale {
		return "磁盘上的程序文件在本次进程启动之后被重新编译过，所以当前跑的" +
			"还是旧程序，代码里新增的接口在这个进程里不存在。在宝塔面板重启" +
			"这个项目即可。"
	}
	return "进程与磁盘上的程序一致。若某个接口报「未知接口」，说明这个路由" +
		"确实没有登记，需要修代码。"
}