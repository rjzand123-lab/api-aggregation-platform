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
