// Trae 扫码登录：轮询结果与用 AuthCode 换 token。
//
// 从 trae_login.go 拆出。这是握手的「后半段」：前端轮询，拿到回调写入
// 的 AuthCode 后一次性兑换 token，并按区域端点组装成与手动上传
// storage.json 同形状的凭据（复用现有转发逻辑）。
//
// 单独成文件的原因：换 token 的字段拼装与凭据形状是全文件最长的逻辑，
// 与发起流程混在一处时两边都难读。

package app

import (
	"encoding/json"
	"strings"
	"time"
)

// TraeLoginPoll 轮询登录结果
//
// 返回 map：status 为 waiting / ready / failed。
// ready 时附带 credential（凭据 JSON 串）与账号信息。
func (a *App) TraeLoginPoll(state string) map[string]any {
	st := a.traeLoginGetState(state)
	if st == nil {
		return map[string]any{"status": "failed", "error": "登录会话已过期，请重新发起"}
	}
	// 没收到回调 → 还在等
	raw, err := a.Redis.Get(traeLoginKey(state) + ":code")
	if err != nil || raw == "" {
		return map[string]any{"status": "waiting"}
	}
	var cb struct {
		Code     string `json:"code"`
		UserID   string `json:"userId"`
		Username string `json:"username"`
	}
	if json.Unmarshal([]byte(raw), &cb) != nil || cb.Code == "" {
		return map[string]any{"status": "waiting"}
	}

	// 有 code 了：换 token
	res, errMsg := a.traeExchangeAuthCode(st, cb.Code)
	if errMsg != "" {
		return map[string]any{"status": "failed", "error": errMsg}
	}
	// 回调里带的身份补进结果（2026-12-11）：授权页当场给的值比事后查接口更权威。
	// 换 token 响应里没有 UserName 时，这里就是唯一的昵称来源。
	if cb.Username != "" && strOf(res, "username") == "" {
		res["username"] = cb.Username
	}
	if cb.UserID != "" && strOf(res, "userId") == "" {
		res["userId"] = cb.UserID
	}
	// 同步补进凭据本身：落库的是 credential 这个 JSON 串，只改外层字段
	// 会让后台列表仍然显示「UID xxx」（列表读的是凭据里的 username）。
	if credStr := strOf(res, "credential"); credStr != "" {
		var cred map[string]any
		if json.Unmarshal([]byte(credStr), &cred) == nil {
			changed := false
			if cb.Username != "" && strings.TrimSpace(strOf(cred, "username")) == "" {
				cred["username"] = cb.Username
				changed = true
			}
			if cb.UserID != "" && strings.TrimSpace(strOf(cred, "userId")) == "" {
				cred["userId"] = cb.UserID
				changed = true
			}
			if changed {
				if b, err := json.Marshal(cred); err == nil {
					res["credential"] = string(b)
				}
			}
		}
	}
	// 一次性：换完立刻清掉 code，避免重复兑换（AuthCode 是一次性的）
	a.Redis.Del(traeLoginKey(state) + ":code")
	return res
}

// traeExchangeAuthCode 用 AuthCode 换 token 并组装凭据
//
// 返回 map（status=ready + credential + username/userId）或错误文案。
func (a *App) traeExchangeAuthCode(st *traeLoginState, authCode string) (map[string]any, string) {
	// 端点按本次登录的区域取：CN/国际版是新版路径，企业版是旧版路径
	ep := traeLoginEndpointOf(st.Region)
	path := ep.ExchangePath
	body := map[string]any{
		"ClientID":     traeLoginClientID,
		"AuthCode":     authCode,
		"CodeVerifier": st.CodeVerifier,
		"DeviceInfo":   st.DeviceInfo,
		"IDEVersion":   st.IDEVersion,
	}
	raw, _ := json.Marshal(body)
	// 请求头必须与官方 this.l("") 一致：
	//   l(t) { return { "Content-Type": "application/json", "x-cloudide-token": t } }
	// AuthCode 流程传空串。少这个头会被上游当成非法客户端。
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"x-cloudide-token", ""},
	}
	res := a.probeHTTP("POST", ep.ExchangeBase+path, headers, raw, traeLoginTimeout*time.Second)
	if res.Err != nil {
		return nil, "换 token 请求失败：" + res.Err.Error()
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return nil, "换 token 响应不是 JSON（HTTP " + Itoa(res.HTTP) + "）"
	}
	// 业务错误（如 20403 设备不匹配）
	if e, ok := j["ResponseMetadata"].(map[string]any); ok {
		if em, ok := e["Error"].(map[string]any); ok {
			if code := strOf(em, "Code"); code != "" {
				msg := strOf(em, "Message")
				return nil, "换 token 被上游拒绝（" + code + " " + msg + "）"
			}
		}
	}
	result, _ := j["Result"].(map[string]any)
	if result == nil {
		return nil, "换 token 响应缺少 Result（HTTP " + Itoa(res.HTTP) + "）"
	}
	token := strOf(result, "Token")
	refresh := strOf(result, "RefreshToken")
	if token == "" {
		return nil, "上游未返回 Token"
	}

	// 组装凭据（形状与手动上传 storage.json 解析出来的一致，复用现有转发逻辑）
	//
	// gateway / accountBase 按本次登录的区域取：写错区域会让凭据虽然能换到
	// token，却在后续推理/积分请求时打到错误集群（表现为 401 或全 404）。
	cred := map[string]any{
		"formatVersion": 2,
		"product":       "trae",
		"gateway":       ep.Gateway,
		"accountBase":   ep.AccountBase,
		"appId":         traeAppIDFor(a, nil),
		// 必须给真实版本号，不能留 0：倍率查询（trae_rates.go）与模型探测
		// （trae_probe.go）把 appVersionCode 直接塞进 X-Ide-Version-Code 头，
		// 上游要求该头是数字版本号，0 会被判非法客户端。推理链路
		// （trae_part4.go）另有兜底值，但这两条链路没有，取默认凭据表的同款值。
		"appVersionCode": traeDefaultVersionCode,
		// function 取 traeDefaultFunction（= chat_v3），不能写 "default"
		//
		// 两次修正叠加在这里：
		//   ① 2026-11-26：此处曾写死 "default"，而它不是合法槽位，导致
		//      **扫码登录得到的账号一律不可用**（上游回 no function config
		//      found），表现为「有的账号能用、有的不能用」。
		//   ② 2026-11-27：改用 chat_v3 而非 solo_agent。实测 solo_agent
		//      几乎必被 4011 限流（Solo 配额池），chat_v3 正常且不丢 tool_calls。
		//      详见 traevault_part2.go 的 traeDefaultFunction 注释。
		//
		// 口径与其它三处保持一致（都取 traeDefaultFunction）：
		//   trae_part4.go   请求构造时 function 为空的兜底
		//   trae_probe.go   目录探测的兜底
		//   traevault_part2.go 默认凭据表
		"function":     traeDefaultFunction,
		"token":        token,
		"refreshToken": refresh,
		"deviceId":     st.DeviceID,
		// 换 token 接口不返回 userId，必须从 JWT 的 data.id 里取。
		// 拿不到 userId 会让上游认不出账号 → 模型目录里看不到 deepseek-v4-flash
		// → 请求被兜底到 solo_agent 槽位 → 由 gemini-2.5-flash 应答（明显变呆）。
		// 详见 trae.go 的 TraeUserIDFromToken。
		"userId":     firstNonEmpty(strOf(result, "UserID"), TraeUserIDFromToken(token)),
		"exportedAt": a.Now().Format("2006-01-02 15:04:05"),
		// 记录我们自己的设备身份：后续自动续期必须用同一套
		"deviceMachine": st.MachineID,
		"devicePrivate": st.PrivateKeyPEM,
	}
	if exp := int64(floatOf(result, "ExpiredAt")); exp > 0 {
		cred["expiresAtMs"] = exp * 1000
	}
	if u := strOf(result, "UserName"); u != "" {
		cred["username"] = u
	}
	// 身份兜底（2026-12-11）：换 token 响应通常不含 UserName，而账号昵称
	// 在后台是「这是哪个号」的唯一可读标识。这里反问一次 GetUserInfo 补上；
	// 失败不影响登录（只是列表显示 UID）。
	a.TraeFillIdentity(cred)
	out, _ := json.Marshal(cred)
	return map[string]any{
		"status":     "ready",
		"credential": string(out),
		// 上游 Result 里的字段是大驼峰 UserID / UserName（与上面写进凭据的
		// "userId" 同源）。这里曾误写成小驼峰 "userId"/"userName"，而 strOf
		// 是大小写敏感的精确取值，于是扫码登录返回的 userId 恒为空——
		// 前端因此拿不到 UID（无法按账号去重），设备号派生也退化成兜底值。
		"userId":   strOf(result, "UserID"),
		"username": strOf(result, "UserName"),
	}, ""
}
