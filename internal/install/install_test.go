package install

import "testing"

// 随机密码必须满足业务侧的强度规则（含字母+数字，8-72 位），
// 否则安装出的管理员账号无法通过登录校验。
func TestRandomPasswordMeetsPolicy(t *testing.T) {
	for i := 0; i < 200; i++ {
		p := randomPassword(16)
		if len(p) != 16 {
			t.Fatalf("长度错误: %q", p)
		}
		var hasLetter, hasDigit bool
		for _, c := range p {
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
				hasLetter = true
			}
			if c >= '0' && c <= '9' {
				hasDigit = true
			}
		}
		if !hasLetter || !hasDigit {
			t.Fatalf("密码 %q 缺少字母或数字", p)
		}
	}
}

// 库名白名单：含反引号/分号等必须被拒（防 DDL 注入）
func TestValidIdent(t *testing.T) {
	good := []string{"api_yiqion_cn", "aiapigo", "db123", "_x"}
	bad := []string{"", "db`x", "db;DROP", "db-name", "db name", "数据库"}
	for _, s := range good {
		if !validIdent(s) {
			t.Errorf("应通过: %q", s)
		}
	}
	for _, s := range bad {
		if validIdent(s) {
			t.Errorf("应拒绝: %q", s)
		}
	}
}

// 建表语句自检：每张表都有 IF NOT EXISTS（保证幂等），且名称唯一
func TestTableDDLWellFormed(t *testing.T) {
	seen := map[string]bool{}
	if len(tableDDL) == 0 {
		t.Fatal("tableDDL 为空")
	}
	for _, td := range tableDDL {
		if seen[td.Name] {
			t.Errorf("表名重复: %s", td.Name)
		}
		seen[td.Name] = true
		want := "CREATE TABLE IF NOT EXISTS `" + td.Name + "`"
		if len(td.SQL) < len(want) || td.SQL[:len(want)] != want {
			t.Errorf("%s 的 DDL 不是幂等写法: %.60s", td.Name, td.SQL)
		}
	}
}
