// SHA1 绑定（标准库，无需外部依赖）
package mydb

import "crypto/sha1"

func newSHA1() hashWriter { return sha1.New() }

type hashWriter interface {
	Write(p []byte) (n int, err error)
	Sum(b []byte) []byte
}
