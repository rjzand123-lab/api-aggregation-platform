// 新建/修改密钥时的档位与类型计算，是「谁能拿到哪些档位」的唯一入口。
package httpsrv

import "aiapigo/internal/app"

// resolveKeyCreatePerms 计算密钥的档位掩码与兼容用 key_type
//
// 返回 (掩码, 密钥类型, 错误文案)。顺序不能换：先校验非法位，
// 再收敛成单档位。档位不再按账号上限裁剪：超出部分由跨档倍率加价，
// 与管理端建密钥/改档位口径一致（2026-11-27 起）。
func (s *Server) resolveKeyCreatePerms(uid, level int, body map[string]any) (int, int, string) {
	mask := appInt(body, "key_tiers")
	if mask == 0 {
		// 未指定：给该账号默认档位（不能是 0，掩码 0 调不到任何源）。
		mask = s.App.EffectiveUserTierMaskFor(uid, level)
	}
	if mask&^app.TierMaskUserEditable != 0 {
		return 0, 0, "档位取值非法"
	}
	mask = app.SingleTierMask(mask)
	return mask, app.KeyTypeFromMask(mask), ""
}
