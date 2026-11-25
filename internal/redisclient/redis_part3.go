// 本文件由 redis.go 按职责拆分而来（原文件超 200 行硬上限）。
package redisclient

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// FlushDB 清空当前库（对应 PHP cache_clear('all')）
func (p *Pool) FlushDB() error {
	_, err := p.Do("FLUSHDB")
	return err
}

// HGetAll 读整个哈希
func (p *Pool) HGetAll(key string) (map[string]string, error) {
	v, err := p.DoPrefixed("HGETALL", key)
	if err != nil {
		return nil, err
	}
	arr, ok := v.([]any)
	if !ok {
		return map[string]string{}, nil
	}
	out := make(map[string]string, len(arr)/2)
	for i := 0; i+1 < len(arr); i += 2 {
		k, _ := arr[i].(string)
		val, _ := arr[i+1].(string)
		out[k] = val
	}
	return out, nil
}

// HSet 写哈希字段
func (p *Pool) HSet(key string, field string, val any) error {
	_, err := p.DoPrefixed("HSET", key, field, val)
	return err
}

// HIncrByFloat 哈希字段浮点自增（字段不存在时按 0 起算）
//
// delta 显式用 'f' 格式化而不是交给 writeCommand 的 'g'：
// 'g' 可能输出 1e+06 这类科学计数法，Redis 虽能解析，但键值在
// redis-cli 里查看时可读性差，排查用量统计时容易看错。
func (p *Pool) HIncrByFloat(key string, field string, delta float64) error {
	_, err := p.DoPrefixed("HINCRBYFLOAT", key, field,
		strconv.FormatFloat(delta, 'f', -1, 64))
	return err
}

// ---------------------------------------------------------------- RESP 编解码

func writeCommand(w io.Writer, args ...any) error {
	var sb strings.Builder
	sb.WriteString("*")
	sb.WriteString(strconv.Itoa(len(args)))
	sb.WriteString("\r\n")
	for _, a := range args {
		var s string
		switch x := a.(type) {
		case string:
			s = x
		case []byte:
			s = string(x)
		case int:
			s = strconv.Itoa(x)
		case int64:
			s = strconv.FormatInt(x, 10)
		case uint64:
			s = strconv.FormatUint(x, 10)
		case float64:
			s = strconv.FormatFloat(x, 'g', -1, 64)
		default:
			s = fmt.Sprint(x)
		}
		sb.WriteString("$")
		sb.WriteString(strconv.Itoa(len(s)))
		sb.WriteString("\r\n")
		sb.WriteString(s)
		sb.WriteString("\r\n")
	}
	_, err := io.WriteString(w, sb.String())
	return err
}

func readReply(r *bufio.Reader) (any, error) {
	line, err := readLine(r)
	if err != nil {
		return nil, err
	}
	if len(line) == 0 {
		return nil, errors.New("redis: empty reply")
	}
	switch line[0] {
	case '+':
		return string(line[1:]), nil
	case '-':
		msg := string(line[1:])
		if strings.HasPrefix(msg, "ERR") || strings.Contains(msg, "no such key") {
			return nil, errors.New("redis: " + msg)
		}
		return nil, errors.New("redis: " + msg)
	case ':':
		n, err := strconv.ParseInt(string(line[1:]), 10, 64)
		if err != nil {
			return nil, err
		}
		return n, nil
	case '$':
		n, err := strconv.Atoi(string(line[1:]))
		if err != nil {
			return nil, err
		}
		if n == -1 {
			return nil, ErrNil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return string(buf[:n]), nil
	case '*':
		n, err := strconv.Atoi(string(line[1:]))
		if err != nil {
			return nil, err
		}
		if n == -1 {
			return nil, ErrNil
		}
		arr := make([]any, 0, n)
		for i := 0; i < n; i++ {
			v, err := readReply(r)
			if err != nil {
				if errors.Is(err, ErrNil) {
					arr = append(arr, nil)
					continue
				}
				return nil, err
			}
			arr = append(arr, v)
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("redis: unexpected reply %q", line)
	}
}

func readLine(r *bufio.Reader) ([]byte, error) {
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	if len(line) >= 2 && line[len(line)-2] == '\r' {
		return line[:len(line)-2], nil
	}
	return line[:len(line)-1], nil
}

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
