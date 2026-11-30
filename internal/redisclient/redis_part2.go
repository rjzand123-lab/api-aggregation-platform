// 本文件由 redis.go 按职责拆分而来（原文件超 200 行硬上限）。
package redisclient

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Key 给键加上全局前缀
//
// 为什么需要：EVAL 的 args[1] 是脚本内容，DoPrefixed 会给它加前缀导致
// Lua 编译失败（见 redis_part4.go 的注释）。所以需要 EVAL 的调用方
// 必须自己给 KEYS 加前缀，而不是走 DoPrefixed。
//
// 本方法把「前缀规则」收在 Pool 内部，调用方不必知道前缀字符串。
func (p *Pool) Key(key string) string {
	return p.cfg.Prefix + key
}

// DoPrefixed 对第一个 key 参数自动加前缀
func (p *Pool) DoPrefixed(args ...any) (any, error) {
	if len(args) < 2 {
		return nil, errors.New("redis: missing key")
	}
	args[1] = p.cfg.Prefix + fmt.Sprint(args[1])
	return p.Do(args...)
}

func (c *Client) do(args ...any) (any, error) {
	_ = c.nc.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := writeCommand(c.nc, args...); err != nil {
		return nil, err
	}
	_ = c.nc.SetReadDeadline(time.Now().Add(3 * time.Second))
	return readReply(c.r)
}

// Get 读字符串；键不存在返回 ErrNil
func (p *Pool) Get(key string) (string, error) {
	v, err := p.DoPrefixed("GET", key)
	if err != nil {
		return "", err
	}
	s, _ := v.(string)
	return s, nil
}

// Set 写字符串
func (p *Pool) Set(key string, val any) error {
	_, err := p.DoPrefixed("SET", key, val)
	return err
}

// SetEX 带过期写字符串
func (p *Pool) SetEX(key string, ttl int, val any) error {
	_, err := p.DoPrefixed("SETEX", key, ttl, val)
	return err
}

// Del 删除键
func (p *Pool) Del(keys ...string) (int64, error) {
	args := make([]any, 0, len(keys)+1)
	args = append(args, "DEL")
	for _, k := range keys {
		args = append(args, p.cfg.Prefix+k)
	}
	v, err := p.Do(args...)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// TTL 剩余秒数（-1 无过期，-2 不存在）
func (p *Pool) TTL(key string) (int64, error) {
	v, err := p.DoPrefixed("TTL", key)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// Expire 设置过期秒数
func (p *Pool) Expire(key string, ttl int) (bool, error) {
	v, err := p.DoPrefixed("EXPIRE", key, ttl)
	if err != nil {
		return false, err
	}
	n, _ := v.(int64)
	return n == 1, nil
}

// Incr 自增
func (p *Pool) Incr(key string) (int64, error) {
	v, err := p.DoPrefixed("INCR", key)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// IncrBy 自增指定值
func (p *Pool) IncrBy(key string, delta int64) (int64, error) {
	v, err := p.DoPrefixed("INCRBY", key, delta)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// SetNX 仅当键不存在时写入，返回是否写入
func (p *Pool) SetNX(key string, val any) (bool, error) {
	v, err := p.DoPrefixed("SETNX", key, val)
	if err != nil {
		return false, err
	}
	n, _ := v.(int64)
	return n == 1, nil
}

// Ping 健康检查
func (p *Pool) Ping() error {
	_, err := p.Do("PING")
	return err
}

// Keys 按模式取键（注意：生产大库应优先用 Scan）
func (p *Pool) Keys(pattern string) ([]string, error) {
	v, err := p.DoPrefixed("KEYS", pattern)
	if err != nil {
		return nil, err
	}
	return toStringSlice(v), nil
}

// Scan 游标扫描，返回 [键, 新游标]
// 注意两点：
//  1. 游标必须作为字符串发送（Redis 不接受整数游标，会报 ERR invalid cursor）
//  2. SCAN 的第一个参数是游标不是键，不能用 DoPrefixed（会把前缀拼到游标上）
func (p *Pool) Scan(cursor uint64, pattern string, count int) ([]string, uint64, error) {
	// 模式需要带前缀，才能扫描到本实例命名空间下的键
	v, err := p.Do("SCAN", strconv.FormatUint(cursor, 10), "MATCH", p.cfg.Prefix+pattern, "COUNT", count)
	if err != nil {
		return nil, 0, err
	}
	arr, ok := v.([]any)
	if !ok || len(arr) != 2 {
		return nil, 0, errors.New("redis: bad SCAN reply")
	}
	cursorStr, _ := arr[0].(string)
	next, _ := strconv.ParseUint(cursorStr, 10, 64)
	keys := toStringSlice(arr[1])
	// SCAN 返回的键已含服务端前缀，去掉前缀以对齐 phpredis OPT_PREFIX 行为
	for i := range keys {
		keys[i] = strings.TrimPrefix(keys[i], p.cfg.Prefix)
	}
	return keys, next, nil
}

// ScanAll 扫描出全部匹配键
func (p *Pool) ScanAll(pattern string) ([]string, error) {
	var cursor uint64
	var out []string
	for {
		keys, next, err := p.Scan(cursor, pattern, 200)
		if err != nil {
			return out, err
		}
		out = append(out, keys...)
		if next == 0 {
			return out, nil
		}
		cursor = next
	}
}
