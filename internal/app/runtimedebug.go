// 运行期调试开关（从 levels.go 拆出）。
//
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"os"
	"path/filepath"
)

// RuntimeDebugOn 运行期调试开关是否开启
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) RuntimeDebugOn() bool {
	on := a.debugFileOn()
	if !on {
		if row, err := a.DB.QueryRow("SELECT svalue FROM settings WHERE skey = 'debug_runtime' LIMIT 1"); err == nil && row != nil {
			if strOf(row, "svalue") == "1" {
				on = true
			}
		}
	}
	// 2026-12-19 审查修复：读到的状态同步到包级原子开关，
	// 避免「状态页显示已开、实际输出仍关」的文件通道与状态位脱节
	SetDebug(on)
	return on
}

// SettingDebugSessionObserve 会话头观测的独立开关（2026-12-08）
//
// 详细决策记录已移入知识库与提交说明。
const SettingDebugSessionObserve = "debug_session_observe"

// DebugSessionObserveOn 是否记录会话头观测（默认关）
func (a *App) DebugSessionObserveOn() bool {
	return a.SettingInt(SettingDebugSessionObserve, 0) == 1
}

// debugFileOn runtime/debug.on 标记文件是否存在（运维手动开关通道）
func (a *App) debugFileOn() bool {
	if a.Cfg.RuntimeDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(a.Cfg.RuntimeDir, "debug.on"))
	return err == nil
}

// SetRuntimeDebug 切换运行期调试开关
//
// 与 PHP 一致：落 settings 表 + runtime/debug.on 文件双写，任一为真即 DEBUG。
func (a *App) SetRuntimeDebug(on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	if err := a.SettingPut("debug_runtime", v); err != nil {
		return err
	}
	path := filepath.Join(a.Cfg.RuntimeDir, "debug.on")
	if on {
		// 目录不存在时先建：RuntimeDir 是按二进制位置推导的，换个部署路径
		// （或二进制被放到别处调试）就可能还没建好，直接写会「保存失败」。
		if err := os.MkdirAll(a.Cfg.RuntimeDir, 0755); err != nil {
			return err
		}
		return osWriteFile(path, []byte("1\n"), 0644)
	}
	_ = osRemove(path)
	return nil
}
