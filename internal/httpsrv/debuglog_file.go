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

// closeDebugFileLocked 关闭常驻句柄。调用方须持 debugMu。
func (s *Server) closeDebugFileLocked() {
	if s.debugFile != nil {
		_ = s.debugFile.Close()
		s.debugFile = nil
	}
}
