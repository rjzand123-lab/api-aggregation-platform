// 新建/修改密钥时的档位与类型计算，是「谁能拿到哪些档位」的唯一入口。
package httpsrv

import "aiapigo/internal/app"

// resolveKeyCreatePerms 计算密钥的档位掩码与兼容用 key_type
//
// 返回 (掩码, 密钥类型, 错误文案)。顺序不能换：先按等级/额度包裁剪，
// 再校验非法位，最后收敛成单档位。上限要含额度包，否则高级量包白买。
func (s *Server) resolveKeyCreatePerms(uid, level int, body map[string]any) (int, int, string) {
	mask := appInt(body, "key_tiers")
	allowed := s.App.EffectiveUserTierMaskFor(uid, level)
	if mask == 0 {
		// 未指定：给该等级/额度包允许的最大档位（不能是 0，
		// 掩码 0 的密钥调不到任何源，等于建了一把废密钥）。
		mask = allowed
	}
	mask &= allowed
	if mask&^app.TierMaskUserEditable != 0 {
		return 0, 0, "档位取值非法"
	}
	mask = app.SingleTierMask(mask)
	return mask, app.KeyTypeFromMask(mask), ""
}
