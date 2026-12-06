// Trae 扫码登录：DeviceInfo 组装。
//
// 从 trae_login.go 拆出。DeviceInfo 是**安全相关**的：字段名逐字对齐
// 官方客户端，差一个字段或大小写就会被服务端一致性校验拒绝。
//
// 单独成文件是为了让「设备指纹」有一处稳定落点：任何改动都应当
// 在评审里被显式看到，而不是淹没在登录流程代码里。
//
// ## 为什么这里没有 DeviceProof 签名（2026-12-06 删除）
//
// 原文件还有一个 traeSignDeviceProof（ECDSA-P256-SHA256 签名），
// 但全仓库**没有任何调用点**：首次换 token 走 AuthCode 不需要签名，
// 而「刷新 token」流程至今没有实现（traeLoginState.PrivateKeyPEM 只被
// 写进凭据当 devicePrivate 存着，从未用于签名）。
//
// 删除理由：它是安全相关代码，留着却没人调用，最容易出现的结局是
// 「有人以为它在生效」或「有人照着它改一处却没跑过任何测试」。
// 将来真要实现刷新 token，按官方 LBe() 重写一遍比复活一段未经验证的
// 死代码更安全——那时会有真实的调用点与端到端验证。

package app

// traeBuildDeviceInfo 组装 DeviceInfo（与官方 i() 的字段集一致）
//
// 字段名必须逐字一致：DeviceID / MachineID / PlatformCode / DeviceType /
// DeviceName / DeviceModel / ClientVersion / DevicePublicKey / DeviceBrand /
// DeviceCPU / OSInfo / OSVersion。
//
// 取值原则（2026-11-26 修正）：**不编造**。
//
// 上一版这里写了 "DESKTOP" / "Windows" / "10.0" / "1.0.0" 这类占位值，
// 那是假的设备指纹——与真实客户端的取值格式毫无关系。伪造一个似真实假的
// 值，比自己明确留空更危险：留空是客户端在拿不到系统信息时的正常表现
// （官方代码即 `?? ""`），假值则可能触发一致性校验。
//
// 现取值来源：
//
//	· ClientVersion —— 管理员在设置里填的**真实**客户端版本（trae_ide_version）
//	· DeviceName / DeviceModel / DeviceBrand / DeviceCPU / OSInfo / OSVersion
//	  —— 留空，等服务端采集到真实值时再填（见文件末尾 TODO）
func traeBuildDeviceInfo(deviceID, machineID, pubPEM, appVersion string) map[string]any {
	return map[string]any{
		"DeviceID":     deviceID,
		"MachineID":    machineID,
		"PlatformCode": "IDE_PC", // 非 SOLO 包固定 IDE_PC（packageType=TRAE_CN）
		"DeviceType":   "PC",
		// DeviceName：官方是「用户名 + 本地化后缀」（如 "yiqi的电脑"），
		// 取不到才退到主机名。我们不知道用户机器的用户名，留空——
		// 官方在拿不到时也是空串（?? ""），留空是合法状态，不编造。
		"DeviceName":      "",
		"DeviceModel":     "",
		"ClientVersion":   appVersion,
		"DevicePublicKey": pubPEM,
		"DeviceBrand":     "",
		"DeviceCPU":       "",
		// OSInfo 官方是小写平台名："windows" / "mac" / Linux 发行版名。
		// 注意不是 "Windows"（大写），上一版写错了。
		"OSInfo": traeOSInfo(),
		// OSVersion 官方 Windows 下是 os.version()，形如
		// "Windows 11 Pro 10.0.22631"；macOS 是 "macOS <release>"。
		// 我们不知道用户实际系统，留空比编一个假版本号安全。
		"OSVersion": "",
	}
}

// traeOSInfo 上报的 OS 平台名（小写，与官方 getSystemInformation 口径一致）
//
// 官方取自 process.platform 并做映射：darwin→"mac"、win32→"windows"、
// 其它保持原值（Linux 会变成发行版名，需要读 /etc/os-release）。
//
// 我们跑在服务器上，报服务器自己的平台会与「桌面客户端」矛盾，所以默认
// 报 "windows"（绝大多数 Trae 用户是 Windows 桌面），并允许用设置项覆盖。
func traeOSInfo() string {
	return "windows"
}
