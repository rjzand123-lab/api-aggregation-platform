// 本文件由 dbparams.go 按职责拆分而来（原文件超 200 行硬上限）。
package install

import (
	"aiapigo/internal/config"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// WriteConfig 生成正式配置文件 common/config.json。
//
// 为什么改成 JSON：这是本项目最后一块 PHP 语法依赖。旧载体是 PHP 数组字面量，
// 只有懂 PHP 的人能手工编辑，也让「纯 Go 项目」这个定位始终名不副实。
// JSON 是标准格式，任何语言、任何编辑器都能读写，不再需要 PHP 语法知识。
//
// 兼容：config.Load 仍能读旧的 config.php（老部署升级不会挂），
// 但**新装一律生成 JSON**，且 JSON 存在时优先于 PHP。
//
// 已存在的文件（JSON 或 PHP）都会先备份，避免误覆盖丢配置。
func WriteConfig(root string, p DBParams, timezone, version string) (string, error) {
	dir := filepath.Join(root, "common")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建 common 目录失败：%w", err)
	}
	path := filepath.Join(dir, "config.json")

	// 备份已有配置（JSON 与旧 PHP 载体都备份，防止升级时丢配置）
	for _, old := range []string{path, filepath.Join(dir, "config.php")} {
		if _, err := os.Stat(old); err != nil {
			continue
		}
		bak := old + ".bak-" + timeStamp()
		if b, rerr := os.ReadFile(old); rerr == nil {
			if werr := os.WriteFile(bak, b, 0o600); werr != nil {
				return "", fmt.Errorf("备份原配置失败：%w", werr)
			}
		}
	}

	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	if version == "" {
		version = "1.2.0"
	}

	cfg := &config.Config{
		DB: config.DBConfig{
			Host: p.Host, Port: p.Port, Name: p.Name,
			User: p.User, Pass: p.Pass, Charset: "utf8mb4",
		},
		Redis: config.RedisConfig{
			Host: p.RedisHost, Port: p.RedisPort, Prefix: p.RedisPrefix,
		},
		Limits:   config.LimitsConfig{SourceMinute: 60},
		Proxy:    config.ProxyConfig{Type: "http"},
		Timezone: timezone,
		Version:  version,
	}
	data, err := config.MarshalJSONConfig(cfg)
	if err != nil {
		return "", fmt.Errorf("生成配置内容失败：%w", err)
	}

	// 权限 600：含数据库密码
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("写入配置文件失败：%w", err)
	}
	return path, nil
}

// timeStamp 生成备份用时间戳
func timeStamp() string {
	return strconv.FormatInt(time.Now().Unix(), 10)
}
