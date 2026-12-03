// 聚合支付平台的签名原语：签名、验签、nonce。
//
// 为什么单独一个文件：签名算法是**跨系统契约**（对方按同一规则重算），
// 一旦与 HTTP 调用、业务逻辑混在一起，改调用流程时很容易顺手改坏拼串顺序，
// 而那种错误在联调时只表现为一个笼统的 40001「签名校验失败」。
// 独立成文件 + 独立单测，是让这段逻辑「改不动」的成本最低的办法。
//
// 规则（https://pay.yiqion.cn/docs 五、签名规则）：
//  1. 取所有**非空**业务参数（排除 sign 本身）
//  2. 按参数名 ASCII 升序（Go 的 sort.Strings 就是字节序 = ASCII 序）
//  3. 拼 k1=v1&k2=v2...，**不做 URL 编码**
//  4. 末尾**直接拼接** API Key（不是作为参数）
//  5. 整串 HMAC-SHA256（key = API Key），输出小写十六进制
package app

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"sort"
	"strings"
)

// Sign 计算平台要求的签名
func Sign(params map[string]string, apiKey string) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		// 空值必须排除：平台侧拼串同样跳过空值，多拼一个 k= 整串就对不上
		if k == "sign" || v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteString("&")
		}
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(params[k])
	}
	b.WriteString(apiKey)

	mac := hmac.New(sha256.New, []byte(apiKey))
	mac.Write([]byte(b.String()))
	return hex.EncodeToString(mac.Sum(nil))
}

// SignEqual 验签（常量时间比较）
//
// 为什么不能用 ==：普通字符串比较在第一个不同字节就返回，攻击者能靠响应
// 时间差逐字节猜出正确签名。签名比对是本项目唯一「猜对了就给钱」的入口，
// 必须按密码级对待，因此走 crypto/subtle。
func SignEqual(params map[string]string, apiKey, want string) bool {
	got := Sign(params, apiKey)
	// 长度不等必然不等：ConstantTimeCompare 对不等长返回 0，
	// 这里显式短路只为可读性——长度本来就写在报文里，不构成信息泄露。
	if len(got) != len(want) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// PayNonce 生成一次性随机串（24 位十六进制）
//
// 平台要求 16-128 位、仅 [A-Za-z0-9_-]。十六进制天然落在字符集内；
// 12 字节随机 = 96 位熵，远高于「同一商户不重复」所需，且长度固定。
// 用 crypto/rand 而非 math/rand：nonce 是防重放凭据，可预测就等于没有。
func PayNonce() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
