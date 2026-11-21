// 小工具与整型/浮点解析，避免引入 strconv 之外的开销，同时保证错误语义清晰。
package mydb

import (
	"errors"
	"strconv"
)

func sha1sum(b []byte) []byte {
	h := newSHA1()
	h.Write(b)
	return h.Sum(nil)
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func utoa(v uint64) string { return strconv.FormatUint(v, 10) }

func ftoa(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func parseIntStrict(s string) (int64, error) { return strconv.ParseInt(s, 10, 64) }

func parseFloatStrict(s string) (float64, error) { return strconv.ParseFloat(s, 64) }

var errUnsupported = errors.New("mydb: unsupported")
