// 零依赖 SQLite 读取器（只读，仅支持解析 Trae 的 state.vscdb）。
//
// 为什么手写：项目约束是零外部依赖，不能用 mattn/go-sqlite3（CGO）或
// modernc.org/sqlite（数万行）。但这里只需要做一件很窄的事：
// 从 ItemTable 表里按 key 取出 value 文本。
//
// 支持的 SQLite 子集（覆盖 VS Code 的 state.vscdb）：
//   - 页大小 512/1024/2048/4096/8192/16384/32768/65536
//   - B-tree 表页（type 13）、叶页与内部页
//   - 行记录格式：varint 长度头 + serial type + body
//   - serial type：NULL/int8/int16/int24/int32/int48/int64/float/blob/text
//   - 溢出页（payload 超过页容量时）
//   - 不支持：WAL 回放（state.vscdb 正常退出时已 checkpoint）、加密页
//
// 安全：**只读解析内存字节**，不落盘、不执行 SQL、不 eval 任何内容。
// 上传文件是不可信输入，所有偏移/长度都做边界校验，越界即返回错误而不是 panic。
package app

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// sqliteMagic SQLite 文件头前 16 字节
var sqliteMagic = []byte("SQLite format 3\x00")

// TraeIsSQLite 判断字节流是否为 SQLite 文件
func TraeIsSQLite(data []byte) bool {
	return len(data) >= 16 && bytes.HasPrefix(data, sqliteMagic)
}

// sqliteDB 只读 SQLite 解析器
type sqliteDB struct {
	data     []byte
	pageSize int
	usable   int
	enc      binary.ByteOrder
	// 缓存已解析的页，避免重复遍历
	visited map[int]bool
}

// errSQLite 解析错误
var errSQLite = errors.New("sqlite: 文件格式不支持或已损坏")

// openSQLite 校验文件头并初始化
func openSQLite(data []byte) (*sqliteDB, error) {
	if !TraeIsSQLite(data) {
		return nil, errSQLite
	}
	if len(data) < 100 {
		return nil, errSQLite
	}
	// 页大小：偏移 16 处 2 字节大端；值 1 表示 65536
	ps := int(binary.BigEndian.Uint16(data[16:18]))
	if ps == 1 {
		ps = 65536
	}
	switch ps {
	case 512, 1024, 2048, 4096, 8192, 16384, 32768, 65536:
	default:
		return nil, errSQLite
	}
	// 文件格式读写版本（偏移 18/19）：1=legacy(rollback journal), 2=WAL
	// 两者都不影响只读解析（WAL 内容可能未 checkpoint，但 state.vscdb 正常退出时已合并）
	if data[18] != 1 && data[18] != 2 {
		return nil, errSQLite
	}
	usable := ps
	if ps != 65536 {
		// 保留区大小（偏移 20）：usable = pageSize - reserved
		reserved := int(data[20])
		usable = ps - reserved
	}
	return &sqliteDB{
		data:     data,
		pageSize: ps,
		usable:   usable,
		enc:      binary.BigEndian, // SQLite 固定大端
		visited:  make(map[int]bool),
	}, nil
}

// page 取第 n 页（1-based）
func (db *sqliteDB) page(n int) ([]byte, error) {
	if n < 1 {
		return nil, errSQLite
	}
	off := (n - 1) * db.pageSize
	if off < 0 || off+db.pageSize > len(db.data) {
		return nil, errSQLite
	}
	return db.data[off : off+db.pageSize], nil
}

// varint 读 SQLite varint（1-9 字节，大端，最多 64 位）
// 返回值和占用字节数
func readVarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < 9 && i < len(b); i++ {
		if i == 8 {
			// 第 9 字节贡献全部 8 位
			v = (v << 8) | uint64(b[i])
			return v, 9
		}
		v = (v << 7) | uint64(b[i]&0x7f)
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
	}
	return v, 0
}

// sqliteValue 一个列值
type sqliteValue struct {
	Kind string // "null"/"int"/"float"/"text"/"blob"
	Int  int64
	F    float64
	Text string
	Blob []byte
}

// String 取文本表示
func (v sqliteValue) String() string {
	switch v.Kind {
	case "text":
		return v.Text
	case "int":
		return itoa(int(v.Int))
	case "float":
		return ""
	case "blob":
		return string(v.Blob)
	}
	return ""
}

// serialSize 由 serial type 推算 body 占用字节数
func serialSize(st uint64) (int, string) {
	switch {
	case st == 0:
		return 0, "null"
	case st >= 1 && st <= 6:
		return []int{0, 1, 2, 3, 4, 6, 8}[st], "int"
	case st == 7:
		return 8, "float"
	case st == 8:
		return 0, "int" // 常量 0
	case st == 9:
		return 0, "int" // 常量 1
	case st >= 12 && st%2 == 0:
		return int((st - 12) / 2), "blob"
	case st >= 13 && st%2 == 1:
		return int((st - 13) / 2), "text"
	}
	return 0, "null"
}
