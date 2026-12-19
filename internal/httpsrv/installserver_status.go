// 安装向导的只读动作：status（状态与默认值）与 check（环境检查）。
//
// 从 installserver.go 拆出（按职责：这两个动作不写安装锁、不建库）。
// 唯一的写盘副作用来自 check → install.CheckEnv → EnsureEncKey：
// 加密密钥缺失时会**生成**它，这是检查项本身的要求（否则安装必然缺密钥）。
package httpsrv

import (
	"log"
	"net/http"

	"aiapigo/internal/install"
)

// status 返回安装状态与默认参数，供页面初始化
//
// migration_marked 一并返回：从 PHP 站迁移过来的库带 install/.migrated 标记，
// 前端据此提示「复用已有库」而不是「全新安装」。
func (s *InstallServer) status(w http.ResponseWriter, r *http.Request) {
	st := install.Detect(s.root)
	d := install.DefaultDBParams()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"data": map[string]any{
			"installed":        st.Installed,
			"config_exists":    st.ConfigExists,
			"migration_marked": st.MigrationMarked,
			"defaults": map[string]any{
				"host":         d.Host,
				"port":         d.Port,
				"redis_host":   d.RedisHost,
				"redis_port":   d.RedisPort,
				"redis_prefix": d.RedisPrefix,
			},
		},
	})
}

// check 环境检查：目录可写、加密密钥、MySQL/Redis 连通性
//
// 详细决策记录已移入知识库与提交说明。
func (s *InstallServer) check(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "只支持 POST"})
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求体必须是合法 JSON"})
		return
	}
	p := installParamsFromBody(body)
	// Normalize 的报错是本项目手写的参数校验文案（"数据库名不能为空"这类），
	// 不含驱动/路径原文，可以原样回显给安装页；连库失败的原文在 run 路径
	// 由 installFail 收敛成固定文案 + 日志（见 installserver_part2.go）。
	if err := p.Normalize(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	items := install.CheckEnv(s.root, p, false)
	canInstall := true
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if it.Required && !it.OK {
			canInstall = false
		}
		detail := it.Detail
		if !it.OK {
			// 2026-12-19 审查修复：失败项只给固定文案，原始错误（含数据库主机/路径）
			// 只写服务端日志，避免匿名安装检查接口成为内网信息侦察入口
			log.Printf("install check failed: %s: %s", it.Name, it.Detail)
			detail = "检查未通过，请查看服务端日志"
		}
		out = append(out, map[string]any{
			"name": it.Name, "ok": it.OK, "detail": detail, "required": it.Required,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"data": map[string]any{"can_install": canInstall, "checks": out},
	})
}
