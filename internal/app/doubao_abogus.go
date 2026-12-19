// 豆包签到请求签名 a_bogus 的纯 Go 实现。
// 移植自 LAVARONG/DoubaoWork2API 的 abogus.py（Apache-2.0，源自 Evil0ctal 项目对 bdms.js 的逆向），
// 使用豆包网页端标识（page_id=26930、aid=497858）；输入为实际发送的 query、body、User-Agent。
package app

import (
	"crypto/rand"
	"strconv"
	"encoding/binary"
	"math/big"
	"strings"
	"time"
)

const (
	abogusAlphabetS3 = "ckdp1h4ZKsUB80/Mfvw36XIgR25+WQAlEi7NLboqYTOPuzmFjJnryx9HVGDaStCe"
	abogusAlphabetS4 = "Dkdpgh2ZmsQB80/MfvV36XI1R45-WUAlEixNLwoqYTOPuzKFjJnry79HbGcaStCe"
	abogusSalt       = "dhzx"
	abogusPayloadKey = 0xD3
	abogusPageID     = 26930
	abogusAID        = 497858
	abogusBrowser    = "1920|947|1920|1032|1920|1032|1920|1080|Win32"
	abogusFortnight  = 1721836800000 // 2024-07-24T16:00:00Z
)

// abogusFieldOrder 五十个标量字段在载荷中的固定排列顺序
var abogusFieldOrder = []string{
	"L34", "L44", "L56", "L61", "L73", "L29", "L70", "L45", "L35", "L49",
	"L38", "L66", "L51", "L68", "L28", "L48", "L64", "L47", "L30", "L71",
	"L26", "L55", "L31", "L69", "L59", "L40", "L62", "L63", "L27", "L72",
	"L41", "L74", "L57", "L52", "L42", "L39", "L33", "L67", "L53", "L43",
	"L65", "L46", "L36", "L24", "L60", "L32", "L79", "L80", "L84", "L85",
}

// abogusDigestChains 三条摘要链（query/body/UA）的槽位与摘要下标
var abogusDigestChains = []struct {
	slots  [3]string
	pick   [2]int
	canary [3]int
}{
	{[3]string{"L48", "L49", "L51"}, [2]int{9, 18}, [3]int{3, 11, 12}},
	{[3]string{"L52", "L53", "L55"}, [2]int{10, 19}, [3]int{4, 8, 9}},
	{[3]string{"L56", "L57", "L59"}, [2]int{11, 21}, [3]int{5, 12, 13}},
}

// abogusRand 简单可注入随机源，便于测试固定输出
type abogusRand struct{ fixed []float64; pos int }

func (r *abogusRand) random() float64 {
	if r != nil && r.fixed != nil {
		if r.pos < len(r.fixed) {
			v := r.fixed[r.pos]
			r.pos++
			return v
		}
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1<<53))
	if err != nil {
		return 0
	}
	return float64(n.Int64()) / float64(int64(1)<<53)
}

func abogusRotl(x uint32, n uint32) uint32 {
	n %= 32
	return (x << n) | (x >> (32 - n))
}

// sm3Sum 标准 SM3 摘要（算法移植自 Python 参考实现）
func sm3Sum(data []byte) [32]byte {
	iv := [8]uint32{0x7380166F, 0x4914B2B9, 0x172442D7, 0xDA8A0600, 0xA96F30BC, 0x163138AA, 0xE38DEE4D, 0xB0FB0E4E}
	ln := len(data)
	msg := make([]byte, 0, ln+72)
	msg = append(msg, data...)
	msg = append(msg, 0x80)
	// Go 的负数取余与 Python 不同，这里必须补到 55 的等价位置
	pad := (55 - ln%64 + 64) % 64
	for i := 0; i < pad; i++ {
		msg = append(msg, 0)
	}
	var lenBytes [8]byte
	binary.BigEndian.PutUint64(lenBytes[:], uint64(ln)*8)
	msg = append(msg, lenBytes[:]...)
	v := iv
	for off := 0; off < len(msg); off += 64 {
		var w [68]uint32
		for i := 0; i < 16; i++ {
			w[i] = binary.BigEndian.Uint32(msg[off+i*4:])
		}
		for j := 16; j < 68; j++ {
			x := w[j-16] ^ w[j-9] ^ abogusRotl(w[j-3], 15)
			w[j] = x ^ abogusRotl(x, 15) ^ abogusRotl(x, 23) ^ abogusRotl(w[j-13], 7) ^ w[j-6]
		}
		a, b, c, d, e, f, g, h := v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7]
		for j := 0; j < 64; j++ {
			var t uint32 = 0x7A879D8A
			if j < 16 {
				t = 0x79CC4519
			}
			ss1 := abogusRotl(abogusRotl(a, 12)+e+abogusRotl(t, uint32(j)), 7)
			ss2 := ss1 ^ abogusRotl(a, 12)
			var ff, gg uint32
			if j < 16 {
				ff, gg = a^b^c, e^f^g
			} else {
				ff = (a & b) | (a & c) | (b & c)
				gg = (e & f) | (^e & g)
			}
			tt1 := ff + d + ss2 + (w[j] ^ w[j+4])
			tt2 := gg + h + ss1 + w[j]
			d, c, b, a = c, abogusRotl(b, 9), a, tt1
			h, g, f, e = g, abogusRotl(f, 19), e, tt2^abogusRotl(tt2, 9)^abogusRotl(tt2, 17)
		}
		v[0] ^= a
		v[1] ^= b
		v[2] ^= c
		v[3] ^= d
		v[4] ^= e
		v[5] ^= f
		v[6] ^= g
		v[7] ^= h
	}
	var out [32]byte
	for i := 0; i < 8; i++ {
		binary.BigEndian.PutUint32(out[i*4:], v[i])
	}
	return out
}

// abogusRC4 非标准 RC4（S 盒降序、密钥调度含乘法），与 SDK 一致
func abogusRC4(key, data []byte) []byte {
	var box [256]byte
	for i := 0; i < 256; i++ {
		box[255-i] = byte(i)
	}
	var j byte
	for i := 0; i < 256; i++ {
		j = j*box[i] + j + key[i%len(key)]
		box[i], box[j] = box[j], box[i]
	}
	out := make([]byte, len(data))
	var i, jj byte
	for idx, b := range data {
		i++
		jj += box[i]
		box[i], box[jj] = box[jj], box[i]
		out[idx] = b ^ box[byte(int(box[i])+int(box[jj]))]
	}
	return out
}

// abogusBase64 SDK 字母表上的 base64
func abogusBase64(data []byte, alphabet string) string {
	var out []byte
	for off := 0; off < len(data); off += 3 {
		end := off + 3
		if end > len(data) {
			end = len(data)
		}
		chunk := data[off:end]
		var block uint32
		for _, b := range chunk {
			block = block<<8 | uint32(b)
		}
		// 不足 3 字节时右侧补零，与参考实现 int.from_bytes(chunk + 零, "big") 一致
		block <<= 8 * uint(3-len(chunk))
		for i := 0; i < len(chunk)+1; i++ {
			shift := 18 - i*6
			out = append(out, alphabet[(block>>uint(shift))&0x3F])
		}
	}
	for len(out)%4 != 0 {
		out = append(out, '=')
	}
	return string(out)
}

// abogusJSBytes 按 JS charCodeAt 规则转字节：低于 U+0100 一字节，否则两字节
func abogusJSBytes(s string) []byte {
	var out []byte
	for _, r := range s {
		if r > 0xFFFF {
			// 代理对按 UTF-16 拆成两个 code unit
			r -= 0x10000
			for _, cu := range []rune{0xD800 + (r>>10), 0xDC00 + (r & 0x3FF)} {
				out = append(out, byte(cu>>8), byte(cu))
			}
			continue
		}
		if r >= 0x100 {
			out = append(out, byte(r>>8))
		}
		out = append(out, byte(r))
	}
	return out
}

func abogusLEBytes(v uint64, n int) []byte {
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = byte(v >> (8 * uint(i)))
	}
	return out
}

func abogusCanary(digest []byte, off int, sentinel byte, fallback byte) byte {
	for _, b := range digest[off:] {
		if b != sentinel {
			return b
		}
	}
	return fallback
}

func abogusDigestOf(text string) []byte {
	h1 := sm3Sum([]byte(text + abogusSalt))
	h2 := sm3Sum(h1[:])
	return h2[:]
}

func abogusUserAgentDigest(ua string) []byte {
	key := []byte{0, 1, 14}
	sealed := abogusRC4(key, abogusJSBytes(strings.TrimSpace(ua)))
	h := sm3Sum([]byte(abogusBase64(sealed, abogusAlphabetS3)))
	return h[:]
}

func abogusChainBytes(digest []byte, pick [2]int, canary [3]int) []byte {
	return []byte{digest[pick[0]], digest[pick[1]], abogusCanary(digest, canary[0], byte(canary[1]), byte(canary[2]))}
}

func abogusFamily(ua string) string {
	l := strings.ToLower(ua)
	for _, name := range []string{"edg", "huawei", "firefox", "chrome", "safari"} {
		if strings.Contains(l, name) {
			if name == "edg" {
				return "edge"
			}
			return name
		}
	}
	return "other"
}

func abogusHeaderNoise(ua string, rng *abogusRand) byte {
	bands := map[string]int{"chrome": 0, "firefox": 40, "safari": 81, "edge": 125, "huawei": 170, "other": 210}
	return byte((bands[abogusFamily(ua)] + int(rng.random()*40)) & 0xFF)
}

func abogusProbeNoise(rng *abogusRand) byte {
	v := int(rng.random() * 240)
	if v > 109 {
		v = v + v%2 + 1
	}
	return byte(v)
}

func abogusTripwireNoise(rng *abogusRand) byte {
	return byte((int(rng.random()*255) & 0x4D) | 0xB2)
}

func abogusMaskPair(pair [2]byte, rng *abogusRand, low, high int, hasLow, hasHigh bool) [4]byte {
	noise := int(rng.random() * 65535)
	if !hasLow {
		low = noise & 0xFF
	}
	if !hasHigh {
		high = (noise >> 8) & 0xFF
	}
	lo := byte(low & 0xFF)
	hi := byte(high & 0xFF)
	return [4]byte{
		(lo & 0xAA) | (pair[0] & 0x55),
		(lo & 0x55) | (pair[0] & 0xAA),
		(hi & 0xAA) | (pair[1] & 0x55),
		(hi & 0x55) | (pair[1] & 0xAA),
	}
}

func abogusExpandNoise(body []byte, rng *abogusRand) []byte {
	var out []byte
	masks := []byte{0x91, 0x42, 0x2C}
	data := []byte{0x6E, 0xBD, 0xD3}
	for off := 0; off < len(body); off += 3 {
		end := off + 3
		if end > len(body) {
			end = len(body)
		}
		group := body[off:end]
		if len(group) < 3 {
			out = append(out, group[0])
			if len(group) > 1 && group[1] != 0 {
				out = append(out, group[1])
			}
			continue
		}
		noise := byte(int(rng.random()*1000) & 0xFF)
		for i := 0; i < 3; i++ {
			out = append(out, (noise&masks[i])|(group[i]&data[i]))
		}
		out = append(out, (group[0]&masks[0])|(group[1]&masks[1])|(group[2]&masks[2]))
	}
	return out
}

// ABogus 为单一浏览器身份计算 a_bogus；userAgent 必须与实际请求头一致
type ABogus struct {
	userAgent  string
	rng        *abogusRand
	nowMs      int64
}

func abogusFields(query, body string, nowMs int64, userAgent string) map[string]int {
	digests := [][]byte{abogusDigestOf(query), abogusDigestOf(body), abogusUserAgentDigest(userAgent)}
	ink := nowMs - 1
	fortnights := (nowMs - abogusFortnight) / (1000 * 60 * 60 * 24 * 14)
	infoBytes := abogusJSBytes(abogusBrowser)
	tailBytes := abogusJSBytes(strconv.Itoa(int((nowMs+3)&0xFF)) + ",")
	fields := map[string]int{
		"L24": 41, "L26": int(fortnights), "L27": 6, "L28": 3,
		"L35": 1, "L36": 0, "L38": 1, "L39": 0, "L66": 3,
		"L79": len(infoBytes) & 0xFF, "L80": (len(infoBytes) >> 8) & 0xFF,
		"L84": len(tailBytes) & 0xFF, "L85": (len(tailBytes) >> 8) & 0xFF,
	}
	for i, b := range abogusLEBytes(uint64(nowMs), 6) {
		fields["L"+strconv.Itoa(29+i)] = int(b)
	}
	for i, b := range abogusLEBytes(14, 4) {
		fields["L"+strconv.Itoa(44+i)] = int(b)
	}
	for i := 0; i < 4; i++ {
		fields["L"+strconv.Itoa(40+i)] = 0
	}
	for i, b := range abogusLEBytes(uint64(ink), 6) {
		fields["L"+strconv.Itoa(60+i)] = int(b)
	}
	for i, b := range abogusLEBytes(abogusPageID, 4) {
		fields["L"+strconv.Itoa(67+i)] = int(b)
	}
	for i, b := range abogusLEBytes(abogusAID, 4) {
		fields["L"+strconv.Itoa(71+i)] = int(b)
	}
	for i, chain := range abogusDigestChains {
		vals := abogusChainBytes(digests[i], chain.pick, chain.canary)
		for j, slot := range chain.slots {
			fields[slot] = int(vals[j])
		}
	}
	return fields
}

// AbogusSign 计算签到请求的 a_bogus（未做百分号编码）。
// query 不含 a_bogus，须含 msToken，且与实际发送的一字不差；body 为实际发送的请求体。
func AbogusSign(userAgent, query, body string, nowMs int64) string {
	if nowMs == 0 {
		nowMs = time.Now().UnixMilli()
	}
	return abogusSignWithRand(userAgent, query, body, nowMs, &abogusRand{})
}

// abogusSignWithRand 可注入随机源，供测试固定输出
func abogusSignWithRand(userAgent, query, body string, nowMs int64, rng *abogusRand) string {
	fields := abogusFields(query, body, nowMs, userAgent)
	v1 := abogusMaskPair([2]byte{1, 0}, rng, 0, 0, false, false)
	v2 := abogusMaskPair([2]byte{1, 0}, rng, int(abogusProbeNoise(rng)), int(abogusTripwireNoise(rng)), true, true)
	version := append(v1[:], v2[:]...)
	checksum := 0
	for _, b := range version {
		checksum ^= int(b)
	}
	for _, name := range abogusFieldOrder {
		checksum ^= fields[name]
	}
	bodyBytes := make([]byte, 0, len(abogusFieldOrder)+len(abogusBrowser)+4)
	for _, name := range abogusFieldOrder {
		bodyBytes = append(bodyBytes, byte(fields[name]))
	}
	bodyBytes = append(bodyBytes, abogusJSBytes(abogusBrowser)...)
	bodyBytes = append(bodyBytes, abogusJSBytes(strconv.Itoa(int((nowMs+3)&0xFF))+",")...)
	bodyBytes = append(bodyBytes, byte(checksum))
	header := abogusMaskPair([2]byte{3, 82}, rng, 0, int(abogusHeaderNoise(userAgent, rng)), false, true)
	frame := abogusExpandNoise(bodyBytes, rng)
	sealed := abogusRC4([]byte{abogusPayloadKey}, append(version, frame...))
	out := append(header[:], sealed...)
	return abogusBase64(out, abogusAlphabetS4)
}
