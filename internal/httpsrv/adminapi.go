// 管理端 API（/api/admin.php?route=...）。
//
// 对齐 PHP api/admin.php + api/admin-routes/*：
//
//	route 查询参数分发；写操作必须带 X-CSRF-Token；
//	响应统一 {"ok":true,"data":...} / {"ok":false,"error":"..."}
//
// 文件划分（2026-11-30 表驱动改造后）：
//
//	adminapi_handlers.go          —— route → 处理器表（存在性/分发/只读/免登录的唯一权威）
//	adminapi_handlers_part2.go    —— 同表的第二部分（按体积拆出，init 合并）
//	adminapi_handlerfns.go        —— 签名适配器
//	adminapi_part2.go             —— 自用模式屏蔽 + 鉴权收口 + 查表分发 + 凭据校验
//
// 新增管理端接口只在 adminapi_handlers.go（或其 part2）加一行，没有第二处要登记。
// 历史教训：改造前「存在性」与「分发」分属两张表，2026-11-30 用脚本比对差集，
// 查出 user_set_relay_enabled / key_compat_set / trae_login_complete 三条
// 线上已坏的路由（前端在调、后端 404），均已随改造补回。
package httpsrv
