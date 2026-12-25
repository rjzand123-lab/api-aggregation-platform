// 静态资源的版本化短缓存：带 ?v=<内容哈希> 且与文件一致时放行短缓存，
// 哈希不符一律回 no-cache。设计与踩坑记录见知识卡片「静态资源缓存策略」。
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

// assetImmutableCC 版本号与内容一致的资源缓存 1 小时
//
// 2026-12-15 曾从「一年 + immutable」改回秒级，因为某页漏刷版本号会让老 URL 被浏览器抱住。
// 2026-12-25 调到 1 小时：秒级缓存让每个 CSS/JS 都回源，公网页面整体偏慢；
// 保留 must-revalidate，版本号刷错最坏 1 小时后收敛。
const assetImmutableCC = "public, max-age=3600, must-revalidate"

// assetHashEntry 文件哈希缓存项；键为路径，按 mtime+size 判失效（无 TTL）。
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

// assetSHA1Short 文件内容 sha1 前 8 位；须与 bump-asset-version.sh 口径一致。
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
