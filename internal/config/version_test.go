// 版本与兼容策略常量测试。
package config

import (
	"strings"
	"testing"
)

func TestVersionConstants(t *testing.T) {
	if strings.TrimSpace(APIVersion) == "" {
		t.Fatal("APIVersion 不能为空")
	}
	if !strings.HasPrefix(APIVersion, "v") {
		t.Fatalf("APIVersion 应以 v 开头：%q", APIVersion)
	}
	if strings.TrimSpace(CompatPolicy) == "" {
		t.Fatal("CompatPolicy 不能为空")
	}
}
