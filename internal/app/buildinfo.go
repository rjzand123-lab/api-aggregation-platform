// 构建身份：当前运行的二进制是**哪一次编译**的（2026-12-08）。
//
// ## 为什么需要这个
//
// 用户反复遇到「未知接口: xxx」而代码明明已经写好。根因不是代码写错，
// 是**跑着的进程还是旧的二进制**：源码改了、重新编译了，但服务没重启，
// 于是新路由在进程里根本不存在。
//
// 这类问题最折磨人的地方是「看起来像 bug，其实是部署状态」：
//   · 报错只说「未知接口」，不说「我是什么时候的版本」
//   · 调试面板里也看不到（旧二进制可能连采集代码都没有）
//
// 所以这里把构建身份编进程序并在启动时打印、在只读探针里返回：
// 一眼就能看出「线上跑的是哪一版」。
//
// ## 取值来源（顺序固定）
//
//  1. 磁盘上的程序文件修改时间 vs 进程启动时间 —— 判断「是不是旧程序」，
//     这是唯一不依赖任何人配合的判据（详见 diskBinaryNewer）
//  2. ldflags 注入的编译时刻（scripts/build.sh 提供）
//  3. Go 自带的 buildinfo（在 git 仓库内编译时自动带 vcs.revision / vcs.time）
//
// 三者都没有就明确写「未知」——不编造一个看起来正常的假时间。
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

// CurrentBuild 当前构建身份
//
// 时间/提交号只解析一次（编译后不会变），但「是不是旧程序」必须**每次现算**：
// 它比的是磁盘文件与进程启动时刻，而磁盘文件随时可能被重新编译替换。
// 早期把整个结果缓存起来，于是重新编译后探针仍然说「一致」——
// 那正好把这个功能最该报的那种情况漏掉了。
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

// diskBinaryNewer 磁盘上的程序文件是否比当前进程更新
//
// ## 为什么不用「编译时间 vs 启动时间」
//
// 编译时间只有两种来源：ldflags 注入（构建脚本给）与 git 提交时间。
// 两者都**不可靠**：
//
//   - 构建脚本没被使用时没有注入
//   - git 提交时间反映的是「代码写于何时」，不是「程序编译于何时」——
//     同一份提交可以今天编译、明天再编译，时间完全不同
//   - 时区与时钟偏差会造出「未来时间戳」这类假象
//
// 而真正要回答的问题是**「磁盘上的程序文件是不是比正在跑的这个新」**。
// 这个可以直接问文件系统：程序文件的修改时间 vs 进程启动时间。
//
// 程序被替换过（重新编译）→ 文件修改时间晚于进程启动 → 跑着的是旧程序。
// 这是唯一不需要任何人配合、也不需要正确注入就能成立的判据。
//
// 注意 os.Executable() 返回的是**路径**：程序被替换后该路径指向新文件，
// 所以 stat 拿到的是新文件的修改时间，正是要比较的那个。
func diskBinaryNewer() bool {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return false
	}
	return fileNewerThan(exe, processStart)
}

// fileNewerThan 文件修改时间是否晚于给定时刻（留 2 秒容差）
//
// 拆成独立函数是为了能测：真实场景需要「先启动进程、再替换程序文件」，
// 测试里没法控制进程启动时刻，只能把比较逻辑单独拎出来验。
//
// 留 2 秒容差：编译完成与进程启动之间可能有极短间隔，
// 且不同文件系统的修改时间精度不同（有的只到秒）。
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
