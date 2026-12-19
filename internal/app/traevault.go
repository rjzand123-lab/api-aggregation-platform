// Trae 本地凭据解密与归一（对应 PHP common/trae-vault.php + trae-vault-parse.php）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// traeHdr 信封头 6 字节（base64 后前缀 "dGMF"）
var traeHdr = []byte{116, 99, 5, 16, 0, 0}

// traeWOE AES 逆 S 盒前 64 字节
var traeWOE = []byte{
	82, 9, 106, 213, 48, 54, 165, 56, 191, 64, 163, 158, 129, 243, 215, 251,
	124, 227, 57, 130, 155, 47, 255, 135, 52, 142, 67, 68, 196, 222, 233, 203,
	84, 123, 148, 50, 166, 194, 35, 61, 238, 76, 149, 11, 66, 250, 195, 78,
	8, 46, 161, 102, 40, 217, 36, 178, 118, 91, 162, 73, 109, 139, 209, 37,
}

// traeVOE 与 WOE 配对使用的异或掩码表
var traeVOE = []byte{
	31, 221, 168, 51, 136, 7, 199, 49, 177, 18, 16, 89, 39, 128, 236, 95,
	96, 81, 127, 169, 25, 181, 74, 13, 45, 229, 122, 159, 147, 201, 156, 239,
	160, 224, 59, 77, 174, 42, 245, 176, 200, 235, 187, 60, 131, 83, 153, 97,
	23, 43, 4, 126, 186, 119, 214, 38, 225, 105, 20, 99, 85, 33, 12, 125,
}

// traeMask WOE ⊕ VOE（64 字节），KDF 的第二段
func traeMask() []byte {
	m := make([]byte, len(traeWOE))
	for i := range traeWOE {
		m[i] = traeWOE[i] ^ traeVOE[i]
	}
	return m
}

// traeKDF 由信封里的 key32 推 aesKey/iv（与 JS 版逐字节等价）
func traeKDF(key32 []byte) (aesKey, iv []byte) {
	h1 := sha512.Sum512(key32)
	n := make([]byte, 0, 128)
	n = append(n, h1[:]...)
	n = append(n, traeMask()...)

	h2 := sha512.Sum512(n)
	out := make([]byte, 0, 128)
	out = append(out, h2[:]...)
	out = append(out, n[64:128]...)
	return out[0:16], out[16:32]
}

// TraeUnseal 解开一个 dGMF 密文
//
// 返回 nil 表示格式错或 SHA512 校验不过（被篡改）。
func TraeUnseal(b64 string) []byte {
	b64 = strings.TrimSpace(b64)
	if !strings.HasPrefix(b64, "dGMF") {
		return nil
	}
	blob, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(blob) < 6+32+16 {
		return nil
	}
	if string(blob[:6]) != string(traeHdr) {
		return nil
	}
	aesKey, iv := traeKDF(blob[6 : 6+32])
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil
	}
	ct := blob[38:]
	if len(ct)%aes.BlockSize != 0 || len(ct) == 0 {
		return nil
	}
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ct)
	// PKCS#7 去填充（openssl_decrypt 自动做，Go 要手工）
	if n := int(plain[len(plain)-1]); n > 0 && n <= aes.BlockSize && n <= len(plain) {
		plain = plain[:len(plain)-n]
	}
	if len(plain) < 64 {
		return nil
	}
	mac := plain[:64]
	text := plain[64:]
	sum := sha512.Sum512(text)
	if string(mac) != string(sum[:]) {
		return nil // 校验不过 → 篡改
	}
	return text
}

// TraeVaultSession 解析出的会话
type TraeVaultSession struct {
	Session  map[string]any
	DeviceID string
	Source   string
}

// traeExtractSession 从原始内容提取会话
func traeExtractSession(raw string) *TraeVaultSession {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	// 情况 A：单个 dGMF 密文串
	if strings.HasPrefix(raw, "dGMF") {
		plain := TraeUnseal(raw)
		if plain == nil {
			return nil
		}
		var j map[string]any
		if json.Unmarshal(plain, &j) != nil {
			return nil
		}
		return &TraeVaultSession{Session: j, Source: "envelope"}
	}
	var doc map[string]any
	if json.Unmarshal([]byte(raw), &doc) != nil {
		return nil
	}
	// 情况 B：storage.json
	// 设备号藏在键名 iCubeAuthInfo://icube-dc:<id> 里，且不保证排在会话条目前，
	// 必须先扫完整份再返回，否则会漏掉 deviceId。
	deviceID := ""
	var session map[string]any
	for k, v := range doc {
		if strings.HasPrefix(k, "iCubeAuthInfo://icube-dc:") {
			deviceID = strings.TrimSpace(strings.TrimPrefix(k, "iCubeAuthInfo://icube-dc:"))
		}
		if session != nil {
			continue
		}
		s, ok := v.(string)
		if !ok || !strings.HasPrefix(s, "dGMF") {
			continue
		}
		plain := TraeUnseal(s)
		if plain == nil {
			continue
		}
		var j map[string]any
		if json.Unmarshal(plain, &j) != nil {
			continue
		}
		if tok, _ := j["token"].(string); strings.TrimSpace(tok) != "" {
			session = j
		}
	}
	if session == nil {
		return nil
	}
	return &TraeVaultSession{Session: session, DeviceID: deviceID, Source: "storage.json"}
}

// TraeVaultParseResult 解析结果
type TraeVaultParseResult struct {
	OK         bool
	Error      string
	Credential map[string]any
	Source     string
	UserID     string
	Username   string
	ExpiredAt  int64
	Expired    bool
	DeviceID   string
}

// ---- 合并自 traevault_part2.go ----

// 本文件由 traevault.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：219 行（200 目标线之上，240 死线之下）。原因：TraeVaultParse（103 行）+ TraeJWTExp + traeDefaultCredential + traeAccountBaseForGateway 全部服务于「把一份 Trae 凭据文本解析成可用结构」，字段清单与默认值表互为依据，拆开要复制同一份字段名常量。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。

// traeDefaultCredential 网关所需的最小凭据
// 详细决策记录已移入知识库与提交说明。
func traeDefaultCredential() map[string]any {
	return map[string]any{
		"product":        "cn",
		"gateway":        "https://trae-api-cn.mchost.guru",
		"accountBase":    "https://api.trae.cn",
		"appId":          traeDefaultAppID,
		"appVersionCode": traeDefaultVersionCode,
		"function":       traeDefaultFunction,
	}
}

// traeAccountBaseForGateway 按推理网关推导账号网关（CN / 国际版两个区域）
//
// 缺省值只覆盖 CN。上传 storage.json 得到的凭据若指向国际版推理网关
// （coresg-normal.trae.ai），账号网关也必须跟着换，否则积分/签到/模型目录全 404。
// 无法识别时返回空串（调用方保留已有值或走缺省）。
func traeAccountBaseForGateway(gateway string) string {
	host := ""
	if u, err := url.Parse(strings.TrimSpace(gateway)); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	switch {
	case host == "":
		return ""
	case host == "coresg-normal.trae.ai" || strings.HasSuffix(host, ".coresg-normal.trae.ai"):
		return "https://growsg-normal.trae.ai" // REGION_GATEWAYS.ai.pay
	case strings.HasSuffix(host, "trae.ai"):
		return "https://growsg-normal.trae.ai"
	}
	return "https://api.trae.cn"
}

// TraeVaultParse 解析 Trae 凭据内容（对应 PHP trae_parse_credential）
func TraeVaultParse(raw string) TraeVaultParseResult {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return TraeVaultParseResult{Error: "内容为空：请上传 storage.json 或粘贴凭据 JSON"}
	}
	if len(raw) > 8*1024*1024 {
		return TraeVaultParseResult{Error: "文件过大（上限 8MB）"}
	}

	var session map[string]any
	deviceID := ""
	source := ""

	// 情况 C：已导出/手工粘贴的明文凭据快照
	var doc map[string]any
	if json.Unmarshal([]byte(raw), &doc) == nil {
		if tok, _ := doc["token"].(string); tok != "" {
			session = doc
			deviceID, _ = doc["deviceId"].(string)
			source = "credential.json"
		}
	}
	if session == nil {
		ex := traeExtractSession(raw)
		if ex == nil {
			return TraeVaultParseResult{
				Error: "未找到可用的 Trae 登录态：请上传桌面端的 storage.json（含 iCubeAuthInfo 条目），或粘贴已导出的 credential.json",
			}
		}
		session = ex.Session
		deviceID = ex.DeviceID
		source = ex.Source
	}

	token := strings.TrimSpace(strOf(session, "token"))
	if token == "" {
		return TraeVaultParseResult{Error: "解密结果里没有 token（该账号可能未登录）"}
	}

	d := traeDefaultCredential()
	product := strOf(session, "product")
	if product == "" {
		product = "cn"
	}
	pick := func(key, def string) string {
		if v := strings.TrimSpace(strOf(session, key)); v != "" {
			return v
		}
		return def
	}
	gateway := pick("gateway", d["gateway"].(string))
	// 账号网关缺省值只覆盖 CN；若推理网关指向国际版，账号网关必须跟着换，
	// 否则积分/签到/模型目录会打到 CN 域名而全部 404。
	accountBaseDefault := traeAccountBaseForGateway(gateway)
	if accountBaseDefault == "" {
		accountBaseDefault = d["accountBase"].(string)
	}
	cred := map[string]any{
		"formatVersion":  2,
		"product":        product,
		"gateway":        gateway,
		"accountBase":    pick("accountBase", pick("host", accountBaseDefault)),
		"appId":          pick("appId", d["appId"].(string)),
		"appVersionCode": d["appVersionCode"],
		"function":       pick("defaultFunction", pick("function", d["function"].(string))),
		"token":          token,
	}
	if avc := intOf(session, "appVersionCode"); avc > 0 {
		cred["appVersionCode"] = avc
	}
	if deviceID != "" {
		cred["deviceId"] = deviceID
	}
	// 账号信息（只用于后台显示身份，便于区分多账号）
	if acc, ok := session["account"].(map[string]any); ok {
		if u := strOf(acc, "username"); u != "" {
			cred["username"] = u
		}
		if uid := strOf(acc, "userId"); uid != "" {
			cred["userId"] = uid
		}
	}
	if uid := strOf(session, "userId"); uid != "" {
		if _, ok := cred["userId"]; !ok {
			cred["userId"] = uid
		}
	}

	exp := TraeJWTExp(token)
	now := time.Now().Unix()
	return TraeVaultParseResult{
		OK:         true,
		Credential: cred,
		Source:     source,
		UserID:     strOf(cred, "userId"),
		Username:   strOf(cred, "username"),
		ExpiredAt:  exp,
		Expired:    exp > 0 && exp < now,
		DeviceID:   deviceID,
	}
}

// TraeJWTExp JWT payload 的 exp（秒）；非法/无 exp 返回 0
func TraeJWTExp(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0
	}
	seg := strings.NewReplacer("-", "+", "_", "/").Replace(parts[1])
	// 补齐 base64 padding
	if pad := len(seg) % 4; pad != 0 {
		seg += strings.Repeat("=", 4-pad)
	}
	b, err := base64.StdEncoding.DecodeString(seg)
	if err != nil {
		return 0
	}
	var j map[string]any
	if json.Unmarshal(b, &j) != nil {
		return 0
	}
	if exp, ok := j["exp"]; ok {
		if f, ok := toFloat(exp); ok {
			return int64(f)
		}
	}
	return 0
}

// traeIsChatCallableFunction 该槽位是否属于「可发聊天请求」的候选
//
// 用于把凭据里可能存在的历史值（solo_agent / default 等）挡在外面：
// 它们要么被限流、要么未开通，一律改写成 traeDefaultFunction。
func traeIsChatCallableFunction(fn string) bool {
	for _, f := range traeChatFunctionFallbacks {
		if f == fn {
			return true
		}
	}
	return false
}

// traeAppIDFor 取本次请求要用的 appId
// 详细决策记录已移入知识库与提交说明。
func traeAppIDFor(a *App, cred map[string]any) string {
	if v := strings.TrimSpace(a.SettingGet("trae_app_id", "")); v != "" {
		return v
	}
	if cred != nil {
		if v := strings.TrimSpace(strOf(cred, "appId")); v != "" && v != "6e6f6b6d6a6b6f6e" {
			return v
		}
	}
	return traeDefaultAppID
}
