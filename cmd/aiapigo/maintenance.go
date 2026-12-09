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
//	aiapigo -maintenance backfill-usage -value <天数>   # 用 request_logs 回填日汇总表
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
	"strconv"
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

	case "import-content":
		// 把站点根下的 HTML 正文导入 content_blocks。
		//
		// 为什么需要独立子命令：启动时会自动导入一次，但「先把内容灌进去、
		// 确认无误后再切换」是更稳妥的上线顺序——自动导入发生在服务启动时，
		// 那时已经对外服务了。有了这个入口，可以先灌数据、只读核对，再重启。
		//
		// 幂等且只补缺：库里已有的键一律不动，不会覆盖管理员改过的文案。
		a, err := app.New(root)
		if err != nil {
			fmt.Fprintln(os.Stderr, "import-content: 初始化失败:", err)
			os.Exit(1)
		}
		if a.DB == nil {
			fmt.Fprintln(os.Stderr, "import-content: 数据库不可用")
			os.Exit(1)
		}
		n := a.ContentImportFromFiles(root)
		fmt.Printf("import-content: 新增 %d 个页面（已存在的键已跳过，未覆盖）\n", n)

	case "sync-content":
		// 把库里的页面正文同步成磁盘文件的当前版本。
		//
		// 与 import-content 的分工：import 只补缺（首次灌数据），
		// sync 以文件为准覆盖（改完页面后用）。见 contentimport_sync.go。
		//
		// 为什么必须有这个入口：页面按整页存 HTML，导入不覆盖，
		// 于是文件改了库里那份永远不动，线上静默用旧版（2026-12-06 事故）。
		a, err := app.New(root)
		if err != nil {
			fmt.Fprintln(os.Stderr, "sync-content: 初始化失败:", err)
			os.Exit(1)
		}
		if a.DB == nil {
			fmt.Fprintln(os.Stderr, "sync-content: 数据库不可用")
			os.Exit(1)
		}
		res, err := a.ContentSyncFromFiles(root)
		if err != nil {
			fmt.Fprintln(os.Stderr, "sync-content:", err)
			os.Exit(1)
		}
		fmt.Printf("sync-content: 更新 %d 条，一致 %d 条，跳过 %d 条\n",
			res.Updated, res.Same, len(res.Skipped))
		for _, s := range res.Skipped {
			fmt.Fprintln(os.Stderr, "  跳过:", s)
		}

	case "probe-input":
		// 实测某源的输入上限：真的往上发，直到上游接不住为止。
		//
		// 为什么需要它：model_meta.context_window 是人手填的，填错时
		// **没有任何报错**——填小了表现为「请求莫名被裁」，填大了表现为
		// 「上游返回 200 空回复」。两种情况都只能靠实测定位。
		//
		// value 格式："源ID[,模型名][,起始字节]"；不传起始字节时用默认阶梯。
		// 每级都是一次真实上游请求（输出压到 1 token），会消耗额度。
		runProbeInput(root, value)

	case "backfill-usage":
		// 用现有明细回填日汇总表（usage_daily / usage_daily_model）。
		//
		// 什么时候需要：功能上线时让图表立刻有历史曲线，而不是等新数据慢慢积累。
		// value 为回填天数（空=默认 90 天）。回填是覆盖式 UPSERT，重复执行结果一致。
		days := 90
		if v := strings.TrimSpace(value); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 || n > 3650 {
				fmt.Fprintln(os.Stderr, "backfill-usage: 天数必须是 1~3650 的整数")
				os.Exit(1)
			}
			days = n
		}
		a, err := app.New(root)
		if err != nil {
			fmt.Fprintln(os.Stderr, "backfill-usage: 初始化失败:", err)
			os.Exit(1)
		}
		if a.DB == nil {
			fmt.Fprintln(os.Stderr, "backfill-usage: 数据库不可用")
			os.Exit(1)
		}
		// 先跑幂等迁移：汇总表是本功能新增的，全新部署或升级后
		// 若服务还没重启过，这两张表尚不存在，回填必然失败。
		a.RunMigrations()
		rows, err := a.UsageDailyBackfill(days)
		if err != nil {
			fmt.Fprintln(os.Stderr, "backfill-usage:", err)
			os.Exit(1)
		}
		fmt.Printf("已回填最近 %d 天，usage_daily 现有 %d 行\n", days, rows)

	default:
		fmt.Fprintf(os.Stderr, "未知维护动作 %q（支持 hash-password / hash-key / sql / import-content / sync-content / backfill-usage）\n", action)
		os.Exit(2)
	}
}
