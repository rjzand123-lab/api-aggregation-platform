// 管理后台目录名探测（目录名即访问路径）。
//
// 为什么需要这个文件：
//   AGENTS.md「项目约束」要求「管理后台路径 = admin 目录名直映射，改目录名即换路径，
//   禁止在配置/入口文件里写死后台路径字符串」。而安装向导完成后要把「去登录」按钮
//   指到后台登录页——早期实现把 "/yqapi/login.html" 硬编码在 install.go 与
//   installserver.go 里，一旦后台目录改名（yqapi → 任意名字）按钮就 404。
//
// 判定思路：不读配置、不写死名字，而是**实地探测站点根下哪个目录是后台**：
//   - 该目录下存在 login.html（后台入口约定）
//   - 且该目录下的页面带有 data-sidebar="admin" 标记（admin 端页面约定）
//   两者同时满足才认，避免把 user/ 或其它目录误判成后台。
//
// 结果只缓存「已探测到」的情形：未安装/目录还不存在时不缓存，
// 这样安装向导新建目录后立刻能探测到，无需重启。
package httpsrv

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// adminDirsExcluded 不是后台的目录（按职责排除，避免逐个枚举开销）
//
// 这些目录要么是工程源码（internal/cmd/common 等），要么是静态资源、
// 运行时产物，即使内部恰好有 login.html 也不该被当成后台入口。
var adminDirsExcluded = map[string]bool{
	"bin": true, "cmd": true, "common": true, "deploy": true,
	"docs": true, "install": true, "internal": true, "proxy": true,
	"runtime": true, "scripts": true, "static": true, "wiki": true,
	"user": true, // 用户端目录，明确排除
}

var (
	adminDirMu    sync.RWMutex
	adminDirCache string // 已探测到的后台目录名（空 = 尚未探测到）
)

// AdminDirName 返回后台目录名（如 "yqapi"）；未探测到返回空串。
//
// 只在探测成功时缓存：安装向导流程里后台目录可能在服务启动后才创建。
func (s *Server) AdminDirName() string {
	root := s.App.Cfg.Root
	if root == "" {
		root = s.Static
	}
	return adminDirNameIn(root)
}

// AdminLoginURL 后台登录页相对地址（探测不到时返回空串，调用方自行省略字段）
func (s *Server) AdminLoginURL() string { return adminLoginURLIn(s.App.Cfg.Root) }

// AdminLoginURL 安装向导模式下的后台登录页地址（此时没有 App，只有 root）
func (s *InstallServer) AdminLoginURL() string { return adminLoginURLIn(s.root) }

// adminLoginURLIn 由站点根推导后台登录页地址
func adminLoginURLIn(root string) string {
	if name := adminDirNameIn(root); name != "" {
		return "/" + name + "/login.html"
	}
	return ""
}

// adminDirNameIn 在给定站点根下探测后台目录名（带成功缓存）
func adminDirNameIn(root string) string {
	adminDirMu.RLock()
	cached := adminDirCache
	adminDirMu.RUnlock()
	if cached != "" {
		return cached
	}
	if root == "" {
		return ""
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if adminDirsExcluded[e.Name()] {
			continue
		}
		// 后台入口约定：目录下有 login.html
		login := filepath.Join(root, e.Name(), "login.html")
		if _, err := os.Stat(login); err != nil {
			continue
		}
		// 且页面确实标了 admin 端（防止把恰好有 login.html 的目录误判）
		if !dirHasAdminMarker(filepath.Join(root, e.Name())) {
			continue
		}
		adminDirMu.Lock()
		adminDirCache = e.Name()
		adminDirMu.Unlock()
		return e.Name()
	}
	return ""
}

// dirHasAdminMarker 目录内是否有页面带 data-sidebar="admin" 标记
//
// 只扫前若干个 .html：后台页面按约定都带该标记，扫全量没有必要。
func dirHasAdminMarker(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	const maxScan = 40
	scanned := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".html") {
			continue
		}
		if scanned >= maxScan {
			break
		}
		scanned++
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		if strings.Contains(string(b), `data-sidebar="admin"`) {
			return true
		}
	}
	return false
}
