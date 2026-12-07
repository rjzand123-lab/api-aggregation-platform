// 本文件由 install.go 按职责拆分而来（原文件超 200 行硬上限）。
package install

import (
	"aiapigo/internal/mydb"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// writeMarker 写入 install/.migrated。
//
// 已有非空标记时不覆盖：生产库的标记是 PHP 迁移版本号（如 "46"），
// 覆盖它会丢失「该库经历过哪些迁移」的信息。只有全新库（标记不存在或为空）才写。
func writeMarker(root string) error {
	dir := filepath.Join(root, "install")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 install 目录失败：%w", err)
	}
	p := filepath.Join(dir, ".migrated")
	if b, err := os.ReadFile(p); err == nil && strings.TrimSpace(string(b)) != "" {
		return nil // 已有标记，保持原样
	}
	if err := os.WriteFile(p, []byte(markerVersion), 0o644); err != nil {
		return fmt.Errorf("写入安装标记失败：%w", err)
	}
	return nil
}

// WriteInitialPasswordFile 把安装生成的管理员初始密码写入站点内 600 权限的
// **一次性文件**，返回文件路径。调用方只把路径写进启动日志，绝不打印密码本身。
//
// 为什么选「一次性文件」而不是「强制首次登录改密」：强制改密要给 admins 加列并
// 做迁移、还要改登录握手协议，改动面大；一次性文件对现有结构零改动，同样避免
// 明文进入长期留存的启动日志。密码在校验通过后由改密接口删除（见
// httpsrv/adminpassword.go 的 removeInitialPasswordFile）。
//
// 权限：0600（仅属主可读写），属主即运行服务的 www 用户。先写 .tmp 再 rename，
// 避免留下半截文件；rename 前 chmod，避免已存在的旧文件保留更宽松的权限。
func WriteInitialPasswordFile(root, password string) (string, error) {
	dir := filepath.Join(root, "install")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建 install 目录失败：%w", err)
	}
	p := filepath.Join(dir, ".admin_initial_password")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(password+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("写入初始密码文件失败：%w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("设置初始密码文件权限失败：%w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("落盘初始密码文件失败：%w", err)
	}
	return p, nil
}

// tableExists 用 information_schema 判断表是否存在（不解析 SHOW TABLES 输出）
func tableExists(pool *mydb.Pool, name string) (bool, error) {
	rows, err := pool.Query(
		"SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?", name)
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// validIdent 校验标识符只含字母数字下划线（库名拼进 DDL 前的最后一道防线）
func validIdent(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		ok := r == '_' ||
			(r >= '0' && r <= '9') ||
			(r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z')
		if !ok {
			return false
		}
	}
	return true
}

// randomPassword 生成含大小写字母与数字的随机密码（满足复杂度校验）
func randomPassword(n int) string {
	const upper = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	const lower = "abcdefghijkmnopqrstuvwxyz"
	const digit = "23456789"
	all := upper + lower + digit
	if n < 3 {
		n = 3
	}
	b := make([]byte, n)
	// 先保证三类字符各出现一次，避免随机结果恰好缺某一类而校验失败
	b[0] = upper[randInt(len(upper))]
	b[1] = lower[randInt(len(lower))]
	b[2] = digit[randInt(len(digit))]
	for i := 3; i < n; i++ {
		b[i] = all[randInt(len(all))]
	}
	// 洗牌，避免前三位的字符类别固定
	for i := len(b) - 1; i > 0; i-- {
		j := randInt(i + 1)
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

// randInt 返回 [0, n) 的密码学随机数
func randInt(n int) int {
	if n <= 0 {
		return 0
	}
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// 熵源不可用时退回时间无关的确定性取模不安全，这里直接 panic：
		// 安装阶段生成弱密码比失败更危险。
		panic("crypto/rand 不可用：" + err.Error())
	}
	v := int(buf[0])<<24 | int(buf[1])<<16 | int(buf[2])<<8 | int(buf[3])
	if v < 0 {
		v = -v
	}
	return v % n
}

// intOfAny 取 map 里的整数（mydb 返回的数值可能是 int64 / string / []byte）
func intOfAny(v any) int {
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	case []byte:
		return atoiPrefix(string(x))
	case string:
		return atoiPrefix(x)
	}
	return 0
}

// atoiPrefix 解析字符串前缀里的数字（COUNT(*) 常以字符串形式返回）
func atoiPrefix(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}
