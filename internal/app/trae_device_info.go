// Trae 扫码登录：DeviceInfo 组装。

package app

// traeBuildDeviceInfo 组装 DeviceInfo（与官方 i() 的字段集一致）
func traeBuildDeviceInfo(deviceID, machineID, pubPEM, appVersion string) map[string]any {
	return traeBuildDeviceInfoProfiled(deviceID, machineID, pubPEM, appVersion, traeDeviceProfile(machineID))
}

// traeBuildDeviceInfoProfiled 带账号设备档案的 DeviceInfo（登录/续期共用）
func traeBuildDeviceInfoProfiled(deviceID, machineID, pubPEM, appVersion string, prof map[string]string) map[string]any {
	return map[string]any{
		"DeviceID":        deviceID,
		"MachineID":       machineID,
		"PlatformCode":    "IDE_PC", // 非 SOLO 包固定 IDE_PC（packageType=TRAE_CN）
		"DeviceType":      "PC",
		"DeviceName":      prof["deviceName"],
		"DeviceModel":     prof["deviceModel"],
		"ClientVersion":   appVersion,
		"DevicePublicKey": pubPEM,
		"DeviceBrand":     prof["deviceBrand"],
		"DeviceCPU":       prof["deviceCpu"],
		"OSInfo":          traeOSInfo(),
		"OSVersion":       prof["osVersion"],
	}
}

// traeOSInfo 上报的 OS 平台名（小写，与官方 getSystemInformation 口径一致）
func traeOSInfo() string {
	return "windows"
}
