// 本文件由 config.go 按职责拆分而来（原文件超 200 行硬上限）。
package config

import (
	"strconv"
	"strings"
)

// parsePHPConfig 解析 PHP 数组载体
//
// 刻意不做通用 PHP 解析（复杂度高、且我们从不执行 PHP），
// 只解析 config.php 这几种固定形态：'key' => 'value' / 'key' => 数字 / 嵌套 array ()。
func parsePHPConfig(c *Config, body string) {
	section := func(name string) string {
		idx := strings.Index(body, "'"+name+"'")
		if idx < 0 {
			return ""
		}
		rest := body[idx:]
		open := strings.Index(rest, "(")
		if open < 0 {
			return ""
		}
		depth := 0
		for i := open; i < len(rest); i++ {
			switch rest[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					return rest[open : i+1]
				}
			}
		}
		return ""
	}
	get := func(sec, key string) string { return phpStringValue(sec, key) }

	if s := section("db"); s != "" {
		c.DB.Host = get(s, "host")
		c.DB.Port = atoi(get(s, "port"), 3306)
		c.DB.Name = get(s, "name")
		c.DB.User = get(s, "user")
		c.DB.Pass = get(s, "pass")
		c.DB.Charset = get(s, "charset")
	}
	if s := section("redis"); s != "" {
		c.Redis.Host = get(s, "host")
		c.Redis.Port = atoi(get(s, "port"), 6379)
		c.Redis.Prefix = get(s, "prefix")
	}
	if s := section("gemini_cli"); s != "" {
		c.GeminiCLI.ClientID = get(s, "client_id")
		c.GeminiCLI.ClientSecret = get(s, "client_secret")
	}
	if s := section("limits"); s != "" {
		c.Limits.SourceMinute = atoi(get(s, "source_minute"), 60)
	}
	if s := section("proxy"); s != "" {
		c.Proxy.Type = get(s, "type")
		c.Proxy.Host = get(s, "host")
		c.Proxy.Port = atoi(get(s, "port"), 0)
		c.Proxy.User = get(s, "user")
		c.Proxy.Pass = get(s, "pass")
	}
	c.Timezone = phpScalar(body, "timezone")
	c.Version = phpScalar(body, "version")
	c.Debug = phpScalar(body, "debug") == "true" || phpScalar(body, "debug") == "1"
}

func atoi(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// phpStringValue 从 PHP 数组片段中取 key 对应的字符串/数字值
func phpStringValue(sec, key string) string {
	needle := "'" + key + "'"
	idx := strings.Index(sec, needle)
	if idx < 0 {
		return ""
	}
	rest := sec[idx+len(needle):]
	arrow := strings.Index(rest, "=>")
	if arrow < 0 {
		return ""
	}
	rest = strings.TrimSpace(rest[arrow+2:])
	if rest == "" {
		return ""
	}
	if rest[0] == '\'' || rest[0] == '"' {
		q := rest[0]
		end := 1
		for end < len(rest) {
			if rest[end] == '\\' {
				end += 2
				continue
			}
			if rest[end] == q {
				break
			}
			end++
		}
		if end >= len(rest) {
			return ""
		}
		return unescapePHP(rest[1:end])
	}
	// 数字或 true/false
	end := 0
	for end < len(rest) && (rest[end] == '-' || rest[end] == '.' || (rest[end] >= '0' && rest[end] <= '9')) {
		end++
	}
	if end > 0 {
		return rest[:end]
	}
	for end < len(rest) && rest[end] != ',' && rest[end] != ')' && rest[end] != '\n' {
		end++
	}
	return strings.TrimSpace(rest[:end])
}

// phpScalar 取顶层的 key => value
func phpScalar(body, key string) string {
	return phpStringValue(body, key)
}

func unescapePHP(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case '\\':
				sb.WriteByte('\\')
			case '\'':
				sb.WriteByte('\'')
			case '"':
				sb.WriteByte('"')
			default:
				sb.WriteByte(s[i])
			}
			continue
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}
