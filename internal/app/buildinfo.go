// 构建身份：当前运行的二进制是哪一次编译的，启动时打印、只读探针返回。
// 取值顺序：ldflags 注入 → Go buildinfo(vcs) → 未知；Stale 每次现算磁盘文件与启动时刻。
package app

import (
	"os"
	"runtime/debug"
	"sync"
	"time"
)

// 可被 -ldflags "-X aiapigo/internal/app.BuildStamp=... -X aiapigo/internal/app.BuildCommit=..."
// 覆盖。默认空表示「未注入」，由 buildinfo 兜底。
var (
	BuildStamp  string
	BuildCommit string
	// AssetVersion 前端静态资源的全局版本号（2026-12-25 起单一来源）。
	//
	// 全部 /static/js、/static/css 共用这一个字符串：改了任何前端文件就把
	// 它升一下（scripts/build.sh 默认用提交号；手工构建可用 -ldflags -X 覆盖），
	// 页面里的资源 URL 就变成新地址，长缓存立刻失效，不用再逐个刷 HTML。
	AssetVersion string
)

var buildOnce sync.Once
var buildCache BuildInfo

// BuildInfo 构建身份
type BuildInfo struct {
	// Time 编译时刻（RFC3339；取不到时为 "未知"）
	Time string `json:"time"`
	// Commit 提交号前 8 位（取不到时为 "未知"）
	Commit string `json:"commit"`
	// Source 取值来源：ldflags / vcs / unknown
	//
	// 保留来源是为了让排查者知道这个时间可不可信：
	// vcs 来自 Go 编译时读到的 git 信息，ldflags 来自构建脚本，
	// unknown 表示两者都没有（那时「未知」是真的未知，不是编译失败）。
	Source string `json:"source"`
	// StartTime 进程启动时刻
	StartTime string `json:"start_time"`
	// Stale 磁盘上的程序文件比当前进程更新 → 跑着的是旧程序
	Stale bool `json:"stale"`
}

var processStart = time.Now()

// CurrentBuild 当前构建身份：时间/提交号只解析一次，Stale 每次现算。
func CurrentBuild() BuildInfo {
	buildOnce.Do(func() {
		buildCache = resolveBuild()
	})
	b := buildCache
	b.Stale = diskBinaryNewer()
	return b
}

func resolveBuild() BuildInfo {
	b := BuildInfo{Time: "未知", Commit: "未知", Source: "unknown"}
	// ① ldflags 注入优先
	if BuildStamp != "" || BuildCommit != "" {
		b.Source = "ldflags"
		if BuildStamp != "" {
			b.Time = BuildStamp
		}
		if BuildCommit != "" {
			b.Commit = shortCommit(BuildCommit)
		}
	}
	// ② Go 自带 buildinfo（在 git 仓库内编译时可用）
	if bi, ok := debug.ReadBuildInfo(); ok {
		var rev, tm string
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.time":
				tm = s.Value
			}
		}
		if b.Source == "unknown" && (rev != "" || tm != "") {
			b.Source = "vcs"
			if tm != "" {
				b.Time = tm
			}
			if rev != "" {
				b.Commit = shortCommit(rev)
			}
		}
	}
	b.StartTime = processStart.Format("2006-01-02 15:04:05")
	b.Stale = diskBinaryNewer()
	return b
}

// diskBinaryNewer 磁盘上的程序文件是否比当前进程新（程序被替换 = 跑着旧程序）。
func diskBinaryNewer() bool {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return false
	}
	return fileNewerThan(exe, processStart)
}

// fileNewerThan 文件修改时间是否晚于给定时刻（留 2 秒容差，拆出便于测试）。
func fileNewerThan(path string, since time.Time) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return fi.ModTime().After(since.Add(2 * time.Second))
}

// shortCommit 提交号取前 8 位（够区分，又不刷屏）
func shortCommit(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}
