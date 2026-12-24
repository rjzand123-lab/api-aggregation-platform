// Qoder 区域解析：国内（qoder.com.cn）与国际（qoder.sh）两套端点。
// 协议依据 dsh-provider-qoder 的 region 端点映射独立实现，不复制其代码。
package app

import "strings"

// Qoder 区域取值（凭据 region 字段；缺省按国内处理，兼容历史凭据）。
const (
	QoderRegionChina  = "china"
	QoderRegionGlobal = "global"
)

// QoderRegion 取凭据区域：只认 global，其余一律按国内（历史凭据无 region）。
func QoderRegion(c *QoderCredential) string {
	if c != nil && strings.EqualFold(strings.TrimSpace(c.Region), QoderRegionGlobal) {
		return QoderRegionGlobal
	}
	return QoderRegionChina
}

// qoderGatewayBase 推理网关基址（默认对话/目录端点拼在它后面）。
func qoderGatewayBase(region string) string {
	if region == QoderRegionGlobal {
		return "https://api3.qoder.sh"
	}
	return QoderGateway
}

// qoderOpenAPIBase OpenAPI 平面基址（PAT 交换/刷新/userinfo/额度/签到）。
func qoderOpenAPIBase(region string) string {
	if region == QoderRegionGlobal {
		return "https://openapi.qoder.sh"
	}
	return QoderOpenAPI
}

// qoderCenterBaseOf 中心网关基址（联网搜索/图片/video 等 pro 服务）。
func qoderCenterBaseOf(region string) string {
	if region == QoderRegionGlobal {
		return "https://center.qoder.sh"
	}
	return "https://gateway.qoder.com.cn"
}

// qoderSessionTypeFor 会话类型：国内 qoderclicn，国际 qodercli。
func qoderSessionTypeFor(region string) string {
	if region == QoderRegionGlobal {
		return "qodercli"
	}
	return QoderSessionType
}

// qoderPATPageURL 生成页地址（面板展示用；与区域对应）。
func qoderPATPageURL(region string) string {
	if region == QoderRegionGlobal {
		return "https://qoder.com/account/integrations"
	}
	return "https://qoder.com.cn/account/integrations"
}

// NormalizeQoderRegion 归一外部传入的区域值（未知值回落国内）。
func NormalizeQoderRegion(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), QoderRegionGlobal) {
		return QoderRegionGlobal
	}
	return QoderRegionChina
}
