// 调试日志的常驻写句柄与轮转（从 debuglog.go 拆出，控制文件行数）。
//
// 改前每条日志都 MkdirAll + OpenFile + Close（全部串在包级锁下）；现在句柄
// 常驻、懒打开一次，按大小轮转，并发由 Server.debugMu 串行化（审查 07🟡16）。
package httpsrv

import (
	"os"
	"path/filepath"
)

// debugLogRotateBytes 调试日志单文件大小上限：超过即轮转（旧文件改名 .1）。
//
// 为什么要轮转：句柄常驻后文件会一直增长，必须给个上限；16MB 足够放
// 数十万条错误，又能避免磁盘被单一日志吃满。
const debugLogRotateBytes = 16 << 20

// debugFileHandle 取常驻写句柄（懒打开 + 按大小轮转）。调用方须持 debugMu。
//
// MkdirAll 只在真正打开时做一次，不再每条日志一次目录 stat + open + close。
func (s *Server) debugFileHandle() (*os.File, error) {
	path := s.debugLogPath()
	if s.debugFile != nil && s.debugSize >= debugLogRotateBytes {
		s.closeDebugFileLocked()
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
		s.debugSize = 0
	}
	// 句柄失效检测：文件被外部删除/替换后，句柄仍指向**已解绑的旧 inode**，
	// 写入会成功但内容永远不出现在磁盘上的那个路径里——日志看起来「什么都没记」。
	//
	// 这是真实踩到的坑：调试日志被清理（或轮转脚本 rm）之后，进程还拿着
	// 旧句柄，之后所有错误都写进了没人能打开的空洞，排查时以为「没产生错误」。
	// 每次写入前比对 inode，不一致就重开。代价是一次 stat（微秒级）。
	if s.debugFile != nil && s.handleStaleLocked(path) {
		s.closeDebugFileLocked()
		s.debugSize = 0
	}
	if s.debugFile == nil {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return nil, err
		}
		s.debugFile = f
		if fi, err := f.Stat(); err == nil {
			s.debugSize = fi.Size()
		}
	}
	return s.debugFile, nil
}

// handleStaleLocked 常驻句柄是否已与磁盘上的路径脱钩。调用方须持 debugMu。
//
// 两种情况算脱钩：
//   - 路径已不存在（文件被删）
//   - 路径存在但 inode 不同（文件被删后重建，或被 mv 替换）
//
// 只比 inode 不比大小：同一文件的正常追加会让大小变化，那不是脱钩。
func (s *Server) handleStaleLocked(path string) bool {
	fi, err := s.debugFile.Stat()
	if err != nil {
		return true // 句柄本身出问题
	}
	pi, err := os.Stat(path)
	if err != nil {
		return true // 路径不存在
	}
	return !os.SameFile(fi, pi)
}

// closeDebugFileLocked 关闭常驻句柄。调用方须持 debugMu。
func (s *Server) closeDebugFileLocked() {
	if s.debugFile != nil {
		_ = s.debugFile.Close()
		s.debugFile = nil
	}
}