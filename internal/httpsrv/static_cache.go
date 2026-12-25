// 静态资源全局版本号与长缓存：全部 js/css 共用 app.AssetVersion，HTML 输出时注入。
// 版本号一变 URL 就变，所以 /static/ 下的 js/css 可放心给一年 + immutable。
package httpsrv

import (
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"aiapigo/internal/app"
)

// assetImmutableCC 带正确版本号的静态资源：一年 + immutable
const assetImmutableCC = "public, max-age=31536000, immutable"

// reAssetVersion 匹配本服务自己发布的 /static/ 资源上的 ?v=xxx
//
// 只认 /static/ 前缀：外部 URL、接口 URL、带别的参数的地址一概不碰。
var reAssetVersion = regexp.MustCompile(`(["'])(/static/(?:js|css)/[A-Za-z0-9_.-]+\.(?:js|css))\?v=[A-Za-z0-9._-]*`)

// reAssetVersionMeta 页面 head 里的全局版本 meta（供 JS 动态加载资源时取用）
var reAssetVersionMeta = regexp.MustCompile(`(<meta\s+name="asset-version"\s+content=")[^"]*(")`)

// assetVersion 当前全局资源版本号
func assetVersion() string {
	if app.AssetVersion != "" {
		return app.AssetVersion
	}
	// 未注入时退回提交号，保证手工构建也有会随提交变化的版本
	if b := app.CurrentBuild(); b.Commit != "" && b.Commit != "未知" {
		return b.Commit
	}
	return "dev"
}

// assetVersioned 把 HTML 里 /static/ 资源的版本号统一替换成当前全局版本号
//
// 占位符 ?v=_v_ 与旧的内容哈希都会被替换，所以历史 HTML 不改也能跟着升级。
func assetVersioned(html string) string {
	v := assetVersion()
	html = reAssetVersion.ReplaceAllString(html, `$1$2?v=`+v)
	return reAssetVersionMeta.ReplaceAllString(html, `${1}`+v+`${2}`)
}

// assetImmutable 本次请求的 js/css 能否发长缓存：请求里的 v 等于当前版本号即可
//
// 版本号不对（老页面、手写链接）返回 false，调用方回 no-cache，下次拿到新 HTML。
func assetImmutable(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	ext := strings.ToLower(filepath.Ext(r.URL.Path))
	if ext != ".js" && ext != ".css" {
		return false
	}
	if r.URL.Query().Get("v") != assetVersion() {
		return false
	}
	w.Header().Set("Cache-Control", assetImmutableCC)
	return true
}

// serveHTMLFile 输出 HTML 文件内容并注入当前资源版本号
//
// ETag 由「文件内容 + 全局版本号」派生：文件没变但版本号变了，ETag 也跟着变，
// 浏览器不会继续用旧 HTML（旧 HTML 里的旧版本号会让静态资源回源）。
func serveHTMLFile(w http.ResponseWriter, r *http.Request, full string) {
	b, err := os.ReadFile(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	etag := pageETagAsset(assetVersion(), string(b))
	h.Set("ETag", etag)
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write([]byte(assetVersioned(string(b))))
}

// pageETagAsset 静态页 ETag：资源版本号 + 正文哈希（文件没变但全局版本号变了也要刷新）
func pageETagAsset(version, body string) string {
	sum := sha1.Sum([]byte(body))
	return "\"" + version + "-" + hex.EncodeToString(sum[:8]) + "\""
}

// serveSelfUseFile 自用模式替代文件输出：HTML 同样注入全局版本号（保持 no-store）
func serveSelfUseFile(w http.ResponseWriter, r *http.Request, full string) {
	if strings.EqualFold(filepath.Ext(full), ".html") {
		b, err := os.ReadFile(full)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(assetVersioned(string(b))))
		return
	}
	http.ServeFile(w, r, full)
}
