// 渠道检查接口的安全边界测试。
package app

import "testing"

func TestSourceHealthInvalidArgs(t *testing.T) {
	a := &App{}
	if _, ok := a.SourceHealth(0); ok {
		t.Fatal("sourceID=0 应返回 false")
	}
	if _, ok := a.SourceHealth(79); ok {
		t.Fatal("无 DB 应返回 false，不能 panic")
	}
}
