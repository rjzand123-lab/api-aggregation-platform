// 管理端用户写操作：建号 / 改档 / 开关反代渠道权限。
//
// 从 adminusers.go 拆出（该文件已达 240 行死线）。拆分依据：adminusers.go 只留
// 「dispatcher + 用户列表查询（读）」，本文件只承担「用户写操作（改库 + 清缓存）」。
// 两者对库的影响面与审查关注点不同：读路径出错是展示错，写路径出错会改错用户权限。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// adminUsersUserCreate user_create 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUserCreate(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	username := strings.TrimSpace(strOf(body, "username"))
	password := strOf(body, "password")
	if username == "" {
		apiErr(w, "用户名不能为空", 400)
		return
	}
	// 用户名格式（2026-12-09 审计修复 #21）：改前只判空 + 重名，超长或含
	// 空白/控制字符的值直接进 INSERT，靠 DB 列长报错 → 回「创建失败」500，
	// 管理员拿不到可操作的提示。这里提前判，文案说清规则。
	if msg := adminUsernameInvalidMsg(username); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// 密码基线：复用注册校验（8 位起、含字母与数字）
	if msg := app.RegisterValidatePassword(password); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if row, _ := s.App.DB.QueryRow("SELECT id FROM users WHERE username = ?", username); row != nil {
		apiErr(w, "用户名已存在", 400)
		return
	}
	hash, herr := HashPassword(password)
	if herr != nil {
		apiErr(w, "密码哈希失败", 500)
		return
	}
	// 等级必须落在 0..LevelMax（**两级体系**，2026-12-04：0 免费 / 1 付费）。
	// 原来不校验，传 level=9 会写进库，之后 LevelName 回落「免费」
	// 而 UserAllowedTierMask 走 >= LevelPaid 分支给全档，
	// 出现「显示免费、权限却是全档」的静默错乱。
	level := appInt(body, "level")
	if level < 0 || level > app.LevelMax {
		apiErr(w, "等级超出范围", 400)
		return
	}
	_, lastID, err := s.App.DB.Exec(
		"INSERT INTO users (username, pass_hash, level, enabled) VALUES (?,?,?,1)",
		username, hash, level)
	if err != nil {
		apiErr(w, "创建失败", 500)
		return
	}
	apiOK(w, map[string]any{"id": lastID})
}

// adminUsernameInvalidMsg 管理端建号时的用户名规则；合法返回空串
//
// 规则：3~32 个字符，只允许字母、数字、下划线、短横线。
//
// 为什么按 rune 而不是 byte 计数：用户可能用中文名，按字节算会把
// 「张三丰」这种 3 个字的合法名误判超长。但字符集只放行 ASCII，
// 因为用户名会出现在日志、URL query 与 rate_counters 的 ckey 里
// （见 adminloginguard.go:8-29 的长度约束说明），空白与控制字符
// 在那三处都会被转义成不可读形态。
func adminUsernameInvalidMsg(name string) string {
	n := len([]rune(name))
	if n < 3 || n > 32 {
		return "用户名长度须为 3-32 个字符"
	}
	for _, c := range name {
		if c == '_' || c == '-' ||
			(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		return "用户名只能包含字母、数字、下划线或短横线"
	}
	return ""
}

// adminUsersUserSetRelayEnabled 开通/关闭某用户的「创建反代渠道」权限
//
// 需求（2026-11-26）：用户可以先建自己的反代渠道，但**只能由管理员开通**，
// 后续演进为付费功能。开通状态存 users.relay_enabled（该列早已存在）。
//
// 安全：只接受 0/1，其余值一律夹紧——避免写入 2、-1 这类值让
// app.UserCanCreateRelaySource 的 == 1 判定失效（表现为「开了但没生效」）。
func (s *Server) adminUsersUserSetRelayEnabled(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	uid := appInt(body, "id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	enabled := 0
	if app.BoolToIntVal(body["enabled"]) == 1 {
		enabled = 1
	}
	// 渠道白名单（2026-11-26 需求：「授权时多选框选择让用户使用的反代渠道」）
	//
	// 协议必须逐个校验合法性：非法值直接拒绝而不是静默丢弃——
	// 静默丢弃会让管理员以为勾上了，实际权限没生效（这类静默失败极难排查）。
	var protos []string
	if raw, ok := body["relay_protocols"]; ok && raw != nil {
		valid := app.RelayProtocols()
		seen := map[string]bool{}
		for _, p := range toStringList(raw) {
			p = strings.ToLower(strings.TrimSpace(p))
			if p == "" {
				continue
			}
			if !valid[p] {
				apiErr(w, "未知的反代渠道："+p, 400)
				return
			}
			if seen[p] {
				continue
			}
			seen[p] = true
			protos = append(protos, p)
		}
	}
	protoStr := strings.Join(protos, ",")
	// 语义收口：没选任何渠道时，总开关必须同时关掉，
	// 否则会出现「enabled=1 但白名单空」的中间态——按 UserRelayProtocols
	// 的兼容规则它会被解释成「全部渠道」，等于把权限放大而不是收回。
	if len(protos) == 0 {
		enabled = 0
	}
	affected, _, err := s.App.DB.Exec(
		"UPDATE users SET relay_enabled = ?, relay_protocols = ? WHERE id = ?",
		enabled, protoStr, uid)
	if err != nil {
		apiErr(w, "更新失败", 500)
		return
	}
	if affected == 0 {
		apiErr(w, "用户不存在", 400)
		return
	}
	// relay_enabled 存在用户行缓存里，改开关必须清缓存即时生效（缺陷 #3）。
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{
		"id": uid, "relay_enabled": enabled, "relay_protocols": protos,
	})
}

// adminUsersUserSetTier user_set_level 路由分支（从 adminUsers 拆出）
//
// ## 2026-12-08：等级不再可改，本接口改为设置「可建密钥档位」
//
// 需求方原话：「我们现在把用户的等级恒定为一，他无论如何都没办法去
// 修改用户等级了，像特权那些就在管理员后台另加字段就好了」。
//
// 所以路由名（user_set_level）保留不动——前端按钮、审计日志、
// 权限表都按这个名字登记，改名要动四处且没有收益；但写入的列换成了
// users.key_tier_level，语义从「这个人是几级」变成「他能建多高的密钥」。
//
// ## 为什么这个字段比旧等级更重要
//
// 它是**跨档加价的基准**：密钥档位决定用户调用时跨几档、要不要付
// ×1.3 / ×1.6 / ×2.0。把它当普通标签随手放开，等于给那个人永久免除
// 跨档费——所以校验必须与旧等级一样严（只接受 0..3）。
//
// level 字段若前端还在传，一律忽略：等级恒为 1，不接受覆盖。
func (s *Server) adminUsersUserSetTier(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	uid := appInt(body, "id")
	// 兼容旧前端：字段名仍读 level，值域改成档位 0..3
	tier := appInt(body, "level")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	// 档位白名单校验（0..TierMax=3）。越界会写出脏值，
	// 而 KeyTierLevelOf 对越界一律回落 0（初级）——
	// 管理员以为放开了，实际没放开，这类"保存成功但没生效"最难查。
	if tier < 0 || tier > app.TierMax {
		apiErr(w, "档位超出范围（0初级 1中级 2高级 3最高）", 400)
		return
	}
	affected, _, err := s.App.DB.Exec(
		"UPDATE users SET key_tier_level = ?, level = ? WHERE id = ?", tier, app.LevelPaid, uid)
	if err != nil {
		apiErr(w, "更新失败", 500)
		return
	}
	if affected == 0 {
		apiErr(w, "用户不存在", 400)
		return
	}
	// 用户行缓存（user:<id>）里存着旧值，鉴权会据此算档位/权限，
	// 不清的话改档位要等 5s TTL 才生效。
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"level": tier, "key_tier_level": tier})
}
