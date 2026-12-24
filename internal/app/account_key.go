// 账号稳定标识（source_keys.account_key）的派生、读取与存量回填。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
)

// DeriveAccountKey 派生账号稳定标识；直接复用 RelayAccountKey，不另起口径。
func DeriveAccountKey(protocol, plain string) string {
	return RelayAccountKey(protocol, plain)
}

// accountPlainDecrypt 解密 key_value；最小 App（Cfg 未初始化）遇到 v2 密文时
// 返回空串而不是在 encKey 里解引用 nil，避免回填/读路径 panic。
func (a *App) accountPlainDecrypt(payload string) string {
	if a == nil {
		return ""
	}
	if a.Cfg == nil && strings.HasPrefix(payload, "v2:") {
		return ""
	}
	return a.KeyDecrypt(payload)
}

// AccountKeyForRow 取密钥行的账号标识：优先读 account_key 列，空则解密回退派生。
func (a *App) AccountKeyForRow(protocol string, row map[string]any) string {
	if row == nil {
		return ""
	}
	if k := strings.TrimSpace(strOf(row, "account_key")); k != "" {
		return k
	}
	return DeriveAccountKey(protocol, a.accountPlainDecrypt(strOf(row, "key_value")))
}

// fillAccountKeys 保证密钥行带 account_key：列存在且有值就用列值，空则按明文派生。
func (a *App) fillAccountKeys(sourceID int, keys []map[string]any) {
	need := false
	for _, k := range keys {
		if strOf(k, "account_key") == "" {
			need = true
			break
		}
	}
	if !need {
		return
	}
	proto := a.sourceProtocolOf(sourceID)
	for _, k := range keys {
		if strOf(k, "account_key") == "" {
			k["account_key"] = a.AccountKeyForRow(proto, k)
		}
	}
}

// BackfillAccountKeys 幂等回填 source_keys.account_key（仅空串行）。
// 列不存在或 DB 不可用返回 0,nil；逐行 UPDATE 只在仍为空串时生效，可重复执行。
func (a *App) BackfillAccountKeys() (int, error) {
	if a == nil || a.DB == nil {
		return 0, nil
	}
	if !a.tableExists("source_keys") || !a.columnExists("source_keys", "account_key") {
		return 0, nil
	}
	rows, err := a.DB.Query(
		"SELECT k.`id` AS id, k.`key_value` AS key_value, s.`protocol` AS protocol" +
			" FROM `source_keys` k LEFT JOIN `api_sources` s ON s.`id` = k.`source_id`" +
			" WHERE k.`account_key` = ''")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, row := range rows {
		id := intOf(row, "id")
		if id <= 0 {
			continue
		}
		key := DeriveAccountKey(strOf(row, "protocol"), a.accountPlainDecrypt(strOf(row, "key_value")))
		if key == "" {
			continue
		}
		affected, _, uerr := a.DB.Exec(
			"UPDATE `source_keys` SET `account_key` = ? WHERE `id` = ? AND `account_key` = ''", key, id)
		if uerr != nil {
			return n, uerr
		}
		if affected > 0 {
			n++
		}
	}
	if n > 0 && a.l1 != nil {
		a.CacheClear("sources")
	}
	return n, nil
}

// SourceKeysWithLimits 某源全部密钥行（带 account_key 与限额列，空 account_key 派生补齐）。
func (a *App) SourceKeysWithLimits(sourceID int) []map[string]any {
	keys := a.SourceKeysAll(sourceID)
	a.fillAccountKeys(sourceID, keys)
	return keys
}
