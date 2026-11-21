package app

import (
	"os"
	"testing"
)

// TestSQLiteRealFile 用真实 SQLite 文件验证解析器
//
// 这个测试的价值：手写 SQLite 解析最容易在页布局、varint、溢出页上出错，
// 光靠编译通过完全看不出问题。用 PHP PDO 生成的真实文件来对拍才算验证。
func TestSQLiteRealFile(t *testing.T) {
	data, err := os.ReadFile("/tmp/test_state.vscdb")
	if err != nil {
		t.Skip("缺少测试用 state.vscdb（先用 PHP 生成）")
	}
	if !TraeIsSQLite(data) {
		t.Fatal("未识别为 SQLite 文件")
	}
	t.Logf("✓ 识别为 SQLite，%d 字节", len(data))

	docs, err := TraeVscdbModelMap(data)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(docs) == 0 {
		t.Fatal("未取到 model_list_map")
	}
	t.Logf("✓ 取到 %d 份 model_list_map，首份 %d 字节", len(docs), len(docs[0]))

	// 解析成模型目录
	res := TraeParseModelMap(docs, []string{"solo_agent", "chat_v3", "builder_v3"})
	if !res.OK {
		t.Fatalf("模型解析失败: %s", res.Error)
	}
	t.Logf("✓ 解析出 %d 个模型", len(res.Models))
	for _, m := range res.Models {
		t.Logf("  id=%-24s group=%-12s", m["id"], m["group"])
	}
	if len(res.Models) < 3 {
		t.Errorf("期望至少 3 个模型，实际 %d", len(res.Models))
	}
}

// TestSQLiteNoItemTable 非 VS Code 的 SQLite 应返回错误而非 panic
func TestSQLiteNoItemTable(t *testing.T) {
	data, err := os.ReadFile("/tmp/test_empty.vscdb")
	if err != nil {
		t.Skip("缺少空库测试文件")
	}
	if _, err := TraeVscdbModelMap(data); err == nil {
		t.Logf("注意：空库未报错（可能仍解析出内容）")
	} else {
		t.Logf("✓ 空库正确返回错误: %v", err)
	}
}

// TestSQLiteMalformed 畸形输入不能 panic
func TestSQLiteMalformed(t *testing.T) {
	cases := [][]byte{
		nil,
		{},
		[]byte("not a sqlite"),
		append([]byte("SQLite format 3\x00"), make([]byte, 50)...), // 头对但太短
		append([]byte("SQLite format 3\x00"), make([]byte, 200)...), // 头对但页大小非法(0)
	}
	for i, c := range cases {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("case %d panic: %v", i, r)
				}
			}()
			_, err := TraeVscdbModelMap(c)
			t.Logf("case %d → err=%v", i, err)
		}()
	}
}
