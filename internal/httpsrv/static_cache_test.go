// 全局静态资源版本号与 /static/ 长缓存测试（2026-12-25）。
//
// 锁住的不变式：
//  1. HTML 里的 /static/ js/css 版本号（占位符或旧哈希）统一换成当前全局版本
//  2. /static/ 只对「v 等于当前版本号」的请求发一年 + immutable，其余保持 no-cache
//  3. HTML 文件输出时注入版本号，且 ETag 随版本号变化
package httpsrv

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aiapigo/internal/app"
)

// withAssetVersion 临时设置全局资源版本号，返回恢复函数
func withAssetVersion(t *testing.T, v string) {
	t.Helper()
	old := app.AssetVersion
	app.AssetVersion = v
	t.Cleanup(func() { app.AssetVersion = old })
}

func TestAssetVersionedReplacesPlaceholderAndHash(t *testing.T) {
	withAssetVersion(t, "v123")
	html := `<script src="/static/js/a.js?v=_v_"></script>` +
		`<link href="/static/css/b.css?v=deadbeef">` +
		`<script src="/api/x?foo=1"></script>` +
		`<script src="/other/static/js/c.js?v=1"></script>`
	out := assetVersioned(html)
	if !strings.Contains(out, `/static/js/a.js?v=v123`) {
		t.Fatalf("占位符未替换：%s", out)
	}
	if !strings.Contains(out, `/static/css/b.css?v=v123`) {
		t.Fatalf("旧哈希未替换：%s", out)
	}
	if !strings.Contains(out, `/api/x?foo=1`) {
		t.Fatalf("接口 URL 被误改：%s", out)
	}
	if !strings.Contains(out, `/other/static/js/c.js?v=1`) {
		t.Fatalf("非 /static/ 开头的路径被误改：%s", out)
	}
}

func TestAssetImmutableOnlyCurrentVersion(t *testing.T) {
	withAssetVersion(t, "v1234")
	req := httptest.NewRequest(http.MethodGet, "/static/js/a.js?v=v1234", nil)
	w := httptest.NewRecorder()
	if !assetImmutable(w, req) {
		t.Fatal("v 等于当前版本号时应命中长缓存")
	}
	if got := w.Header().Get("Cache-Control"); got != assetImmutableCC {
		t.Fatalf("Cache-Control = %q，期望 %q", got, assetImmutableCC)
	}

	req = httptest.NewRequest(http.MethodGet, "/static/js/a.js?v=old", nil)
	w = httptest.NewRecorder()
	if assetImmutable(w, req) {
		t.Fatal("版本号不一致不应命中长缓存")
	}
	if got := w.Header().Get("Cache-Control"); got != "" {
		t.Fatalf("未命中时不应设置 Cache-Control，实际 %q", got)
	}

	// 非 js/css（如 html）不走长缓存
	req = httptest.NewRequest(http.MethodGet, "/static/install.html?v=v1234", nil)
	w = httptest.NewRecorder()
	if assetImmutable(w, req) {
		t.Fatal("html 不应命中静态资源长缓存")
	}
}

func TestServeHTMLFileInjectsVersionAndETagChanges(t *testing.T) {
	withAssetVersion(t, "v999")
	dir := t.TempDir()
	full := filepath.Join(dir, "page.html")
	body := `<html><head><script src="/static/js/a.js?v=_v_"></script></head><body>x</body></html>`
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatalf("写测试页失败：%v", err)
	}

	w := httptest.NewRecorder()
	serveHTMLFile(w, httptest.NewRequest(http.MethodGet, "/page.html", nil), full)
	if !strings.Contains(w.Body.String(), "/static/js/a.js?v=v999") {
		t.Fatalf("输出未注入版本号：%s", w.Body.String())
	}
	etag1 := w.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("缺少 ETag")
	}

	withAssetVersion(t, "v1000")
	w2 := httptest.NewRecorder()
	serveHTMLFile(w2, httptest.NewRequest(http.MethodGet, "/page.html", nil), full)
	if w2.Header().Get("ETag") == etag1 {
		t.Fatal("全局版本号变化后 ETag 必须变化，否则浏览器一直拿旧 HTML")
	}
	if !strings.Contains(w2.Body.String(), "/static/js/a.js?v=v1000") {
		t.Fatalf("版本号未刷新：%s", w2.Body.String())
	}
}
