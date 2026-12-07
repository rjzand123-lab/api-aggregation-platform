// 静态资源的版本化长缓存（2026-12-07 性能治理）。
//
// ## 为什么改
//
// 治理前 static.go 对所有静态文件统一发 no-cache：后台三个页面每次打开
// 都要把 25~53 个 js/css 回源校验一遍。手机网络 RTT≈100ms、HTTP/1.1 六并发，
// shop.html 的 53 个资源就是 9 轮往返 ≈900ms 纯等待——这才是「明显延迟」
// 的主因（SQL 实测合计只有约 340ms，不足以解释现象）。
//
// ## 为什么现在能长缓存
//
// 旧实现做不到长缓存，障碍是「引用处普遍没有版本号，内容变→URL 不变」，
// 长缓存会让用户永久卡在旧文件（历史上踩过三次「改了没反应」）。
// 现在 scripts/bump-asset-version.sh 把全部 js/css 引用都补成
// ?v=<内容 sha1 前 8 位>，内容变则 URL 变，长缓存的前提才成立。
//
// ## 为什么必须比对哈希，而不是「有没有 v= 参数」
//
// v= 只是 HTML 里写死的一串字符，它等不等于当前文件内容，脚本没跑就不知道。
// 只看「有 v=」就发长缓存的话：文件改了、脚本忘了跑 → URL 仍是旧 v →
// 浏览器抱着旧副本一年不回来，正是上面那个历史故障。
// 比对之后两种情形都安全：
//   - 哈希不符 = 内容已变，回 no-cache，浏览器立刻拿到新文件
//     （下次脚本一跑，新哈希进 URL，又能长缓存）；
//   - 哈希相符 = 这个 URL 确实对应这份内容，缓存一年不会有错。
//
// ## 为什么只对 js/css 生效
//
// HTML 走内容库（servePageFromContent），后台随时能改，文件哈希代表不了
// 它实际输出的字节，必须继续回源校验。自用模式的替代资源在上面已先行
// 返回 no-store，也走不到这里。
package httpsrv

import (
	"crypto/sha1"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// assetImmutableCC 版本号与内容一致的资源可以缓存一年
const assetImmutableCC = "public, max-age=31536000, immutable"

// assetHashEntry 一个文件的哈希缓存项
//
// 键 = 路径，值里带 mtime+size：文件没变就只 stat 不读盘。
// 这里不用 a.l1（TTL 缓存）：文件哈希没有「过期」概念，过期只会白读一次盘，
// 正确性靠 mtime+size 判断。键数上限天然等于站点里 js/css 的文件数，
// 不存在 ttlcache 文件头讲的「伪 key 无界增长」问题。
type assetHashEntry struct {
	modTime int64
	size    int64
	hash    string
}

var assetHashCache = struct {
	mu sync.RWMutex
	m  map[string]assetHashEntry
}{m: make(map[string]assetHashEntry)}

// assetImmutable 本次请求能否发长缓存；能则顺手写好 Cache-Control 并返回 true
//
// 返回 false 时调用方维持原有的 no-cache 回源校验。
func assetImmutable(w http.ResponseWriter, r *http.Request, root string) bool {
	// 只认 GET/HEAD：其它方法本就不该被缓存，也没有内容哈希语义
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	ext := strings.ToLower(filepath.Ext(r.URL.Path))
	if ext != ".js" && ext != ".css" {
		return false
	}
	v := r.URL.Query().Get("v")
	if v == "" {
		return false
	}
	full := filepath.Join(root, filepath.Clean("/"+r.URL.Path))
	h, err := assetSHA1Short(full)
	if err != nil || h != v {
		return false
	}
	w.Header().Set("Cache-Control", assetImmutableCC)
	return true
}

// assetSHA1Short 文件内容 sha1 前 8 位
//
// 必须与 scripts/bump-asset-version.sh 的 `sha1sum | cut -c1-8` 完全一致
// （同一算法、同一长度、小写十六进制），否则哈希永远对不上，长缓存永不生效。
//
// 只对「存在的普通文件」算哈希：目录、缺失文件一律返回错误，让调用方回退
// no-cache，不会把一次探测性请求变成缓存条目。
func assetSHA1Short(full string) (string, error) {
	fi, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", os.ErrNotExist
	}
	mod, size := fi.ModTime().UnixNano(), fi.Size()

	assetHashCache.mu.RLock()
	e, ok := assetHashCache.m[full]
	assetHashCache.mu.RUnlock()
	if ok && e.modTime == mod && e.size == size {
		return e.hash, nil
	}

	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha1.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	h := hex.EncodeToString(sum.Sum(nil))[:8]

	assetHashCache.mu.Lock()
	assetHashCache.m[full] = assetHashEntry{modTime: mod, size: size, hash: h}
	assetHashCache.mu.Unlock()
	return h, nil
}
