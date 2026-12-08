// 运行期调试开关（从 levels.go 拆出）。
//
// 拆分理由：levels.go 在 2026-12-04 承担了「用户等级两级化」的说明与
// 常量定义，内容变长；而调试开关与等级毫无关系——它只是恰好历史上
// 被放在同一个文件里（都源自 PHP 的 common/levels.php）。
//
// 按职责拆开后，levels.go 只讲「等级是什么」，本文件只讲「调试怎么开」。
package app

import (
	"os"
	"path/filepath"
)

// RuntimeDebugOn 运行期调试开关是否开启
//
// 双写任一为真即视为开启（与 SetRuntimeDebug 的写入方式对称）：
//  1. settings 表的 debug_runtime（后台按钮的主存储）
//  2. runtime/debug.on 标记文件（运维可直接 touch/rm 切换，无需进后台）
//
// 为什么必须读文件：早期实现只写不读，文件成了永久无人读取的死代码——
// 运维按注释「touch runtime/debug.on 即可开启调试」操作后毫无效果，
// 排查时还会误判「开关坏了」。这里补上读取，让写入的两处都真正生效。
func (a *App) RuntimeDebugOn() bool {
	if row, err := a.DB.QueryRow("SELECT svalue FROM settings WHERE skey = 'debug_runtime' LIMIT 1"); err == nil && row != nil {
		if strOf(row, "svalue") == "1" {
			return true
		}
	}
	return a.debugFileOn()
}

// SettingDebugSessionObserve 会话头观测的独立开关（2026-12-08）
//
// ## 为什么要从「调试总开关」里拆出来
//
// 会话头观测是**每次调用写一条** DEBUG 记录，而真错误是偶发的。
// 两者混在一个列表里，错误被彻底淹没——用户的原话是
// 「每一次都是一堆那个会话头指纹之类的东西显示出来」。
//
// 拆开后：总开关只管真错误（4xx/5xx/panic/逻辑异常），
// 这个开关只在排查「会话粘性没生效」时才临时打开。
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
