// 维护子命令：供运维脚本使用的底层原语
//
// 为什么需要它：项目删除 PHP 后，scripts/ 下的探活脚本原本靠 php -r 调
// key_hash()/password_hash() 与直接执行 SQL。这些能力不该重新引入 PHP，
// 但 shell 也无法自己算 Argon2id。所以由本二进制提供一个受控入口。
//
// 用法（只读或明确指定动作，不做任何隐式写操作）：
//
//	aiapigo -maintenance hash-password -value <明文>   # 输出 Argon2id 哈希
//	aiapigo -maintenance hash-key      -value <明文>   # 输出客户端密钥哈希（h:sha256）
//	aiapigo -maintenance sql           -value "<SQL>"  # 执行一条 SQL（脚本自建测试数据用）
//
// 安全约束：
//   - 必须显式传 -maintenance，正常启动路径完全不受影响
//   - sql 模式只允许在 root 可读配置的前提下执行，且不做结果格式化输出
//     （避免被当成通用数据库客户端滥用）
//   - 明文密码从命令行传入会留在 shell history，运维脚本应改用 stdin
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/password"
)

// runMaintenance 执行维护子命令
func runMaintenance(root, action, value string) {
	switch action {
	case "hash-password":
		h, err := password.HashArgon2id(value)
		if err != nil {
			fmt.Fprintln(os.Stderr, "hash-password:", err)
			os.Exit(1)
		}
		fmt.Println(h)

	case "hash-key":
		// 与 internal/app 的 keyHash 保持同一格式：h: + sha256 hex
		sum := sha256.Sum256([]byte(value))
		fmt.Println("h:" + hex.EncodeToString(sum[:]))

	case "sql":
		sql := strings.TrimSpace(value)
		if sql == "" {
			fmt.Fprintln(os.Stderr, "sql: 空语句")
			os.Exit(1)
		}
		a, err := app.New(root)
		if err != nil {
			fmt.Fprintln(os.Stderr, "sql: 初始化失败:", err)
			os.Exit(1)
		}
		if a.DB == nil {
			fmt.Fprintln(os.Stderr, "sql: 数据库不可用")
			os.Exit(1)
		}
		if _, _, err := a.DB.Exec(sql); err != nil {
			fmt.Fprintln(os.Stderr, "sql:", err)
			os.Exit(1)
		}

	default:
		fmt.Fprintf(os.Stderr, "未知维护动作 %q（支持 hash-password / hash-key / sql）\n", action)
		os.Exit(2)
	}
}
