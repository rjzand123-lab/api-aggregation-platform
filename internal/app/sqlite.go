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
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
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

// decodeValue 按 serial type 解出值
func decodeValue(st uint64, b []byte) sqliteValue {
	switch st {
	case 0:
		return sqliteValue{Kind: "null"}
	case 8:
		return sqliteValue{Kind: "int", Int: 0}
	case 9:
		return sqliteValue{Kind: "int", Int: 1}
	case 7:
		if len(b) < 8 {
			return sqliteValue{Kind: "null"}
		}
		bits := binary.BigEndian.Uint64(b[:8])
		return sqliteValue{Kind: "float", F: math.Float64frombits(bits)}
	}
	n, kind := serialSize(st)
	if n > len(b) {
		n = len(b)
	}
	switch kind {
	case "int":
		var v int64
		// 大端有符号扩展
		for i := 0; i < n; i++ {
			v = (v << 8) | int64(b[i])
		}
		// 符号位扩展
		if n > 0 && n < 8 {
			shift := uint(64 - 8*n)
			v = (v << shift) >> shift
		}
		return sqliteValue{Kind: "int", Int: v}
	case "text":
		return sqliteValue{Kind: "text", Text: string(b[:n])}
	case "blob":
		cp := make([]byte, n)
		copy(cp, b[:n])
		return sqliteValue{Kind: "blob", Blob: cp}
	}
	return sqliteValue{Kind: "null"}
}

// row 一行（列值切片）
type sqliteRow []sqliteValue

// readPayload 读取 payload（处理溢出页链）
func (db *sqliteDB) readPayload(payload []byte, overflowPage int, total int) []byte {
	out := make([]byte, 0, total)
	out = append(out, payload...)
	cur := overflowPage
	for cur > 0 && len(out) < total {
		pg, err := db.page(cur)
		if err != nil {
			break
		}
		if db.visited[cur] {
			break // 环，防死循环
		}
		db.visited[cur] = true
		// 溢出页：前 4 字节是下一页号，其余是数据
		next := int(binary.BigEndian.Uint32(pg[0:4]))
		out = append(out, pg[4:db.usable]...)
		cur = next
	}
	if len(out) > total {
		out = out[:total]
	}
	return out
}

// walkTable 遍历 B-tree 表页，对每行回调
//
// 返回 false 表示中止遍历。
func (db *sqliteDB) walkTable(rootPage int, leafBytes int, onRow func(row sqliteRow) bool) error {
	visitedPages := make(map[int]bool)
	var walk func(pgno int, depth int) (bool, error)
	walk = func(pgno int, depth int) (bool, error) {
		if depth > 32 || visitedPages[pgno] {
			return false, nil
		}
		visitedPages[pgno] = true
		pg, err := db.page(pgno)
		if err != nil {
			return false, err
		}
		hdrOff := 0
		if pgno == 1 {
			hdrOff = 100 // 第 1 页有 100 字节文件头
		}
		if hdrOff+8 > len(pg) {
			return false, errSQLite
		}
		pageType := pg[hdrOff]
		nCells := int(binary.BigEndian.Uint16(pg[hdrOff+3 : hdrOff+5]))
		// cell pointer 数组起点
		ptrBase := hdrOff + 8
		if pageType == 0x0d { // 叶表页
			ptrBase = hdrOff + 8
		} else if pageType == 0x05 { // 内部表页
			ptrBase = hdrOff + 12
		} else {
			return false, nil // 非表页（索引页等）
		}
		for i := 0; i < nCells; i++ {
			p := ptrBase + i*2
			if p+2 > len(pg) {
				break
			}
			cellOff := int(binary.BigEndian.Uint16(pg[p : p+2]))
			if cellOff <= 0 || cellOff >= len(pg) {
				continue
			}
			if pageType == 0x05 {
				// 内部页：4 字节左子页号 + varint key
				if cellOff+4 > len(pg) {
					continue
				}
				child := int(binary.BigEndian.Uint32(pg[cellOff : cellOff+4]))
				stop, werr := walk(child, depth+1)
				if werr != nil {
					return false, werr
				}
				if stop {
					return true, nil
				}
				continue
			}
			// 叶页：varint payloadLen + varint rowid + payload(+溢出页)
			off := cellOff
			payloadLen, n1 := readVarint(pg[off:])
			if n1 == 0 {
				continue
			}
			off += n1
			_, n2 := readVarint(pg[off:])
			if n2 == 0 {
				continue
			}
			off += n2
			// 本地 payload 大小：U = usable - 35
			u := db.usable - 35
			var local, overflow int
			plen := int(payloadLen)
			if plen <= u {
				local = plen
				overflow = 0
			} else {
				// M = ((U-12)*32/255)-23
				m := ((u - 12) * 32 / 255) - 23
				k := m + ((plen - m) % (u - 4))
				if k <= u {
					local = k
				} else {
					local = m
				}
				// 本地 payload 后面的 4 字节是溢出页号
				if off+local+4 > len(pg) {
					continue
				}
				overflow = int(binary.BigEndian.Uint32(pg[off+local : off+local+4]))
			}
			if off+local > len(pg) {
				continue
			}
			payload := pg[off : off+local]
			if overflow > 0 {
				payload = db.readPayload(payload, overflow, plen)
			}
			row, rerr := parseRecord(payload, leafBytes)
			if rerr != nil {
				continue
			}
			if !onRow(row) {
				return true, nil
			}
		}
		return false, nil
	}
	_, err := walk(rootPage, 0)
	return err
}

// parseRecord 解析一行记录
func parseRecord(payload []byte, _ int) (sqliteRow, error) {
	if len(payload) == 0 {
		return nil, errSQLite
	}
	// header: varint headerLen, 然后一串 varint serial type
	headerLen, n := readVarint(payload)
	if n == 0 || int(headerLen) > len(payload) {
		return nil, errSQLite
	}
	hdr := payload[n:headerLen]
	body := payload[headerLen:]

	// 先读全部 serial type
	var serials []uint64
	pos := 0
	for pos < len(hdr) {
		st, k := readVarint(hdr[pos:])
		if k == 0 {
			break
		}
		serials = append(serials, st)
		pos += k
	}

	row := make(sqliteRow, 0, len(serials))
	bpos := 0
	for _, st := range serials {
		size, _ := serialSize(st)
		if bpos+size > len(body) {
			row = append(row, sqliteValue{Kind: "null"})
			bpos = len(body)
			continue
		}
		row = append(row, decodeValue(st, body[bpos:bpos+size]))
		bpos += size
	}
	return row, nil
}

// TraeVscdbModelMap 从 state.vscdb 提取 model_list_map 的原始 JSON
//
// 对齐 PHP：查 ItemTable 表，key 匹配 AI.agent.model.model_list_map，
// 同一账号可能并存多份（不同窗口/版本写入），需要全部返回供合并。
func TraeVscdbModelMap(data []byte) ([]string, error) {
	db, err := openSQLite(data)
	if err != nil {
		return nil, err
	}
	// schema 从第 1 页读（sqlite_master），找 ItemTable 的 rootpage
	itemRoot := 0
	if err := db.walkTable(1, 1, func(row sqliteRow) bool {
		// sqlite_master: type, name, tbl_name, rootpage, sql
		if len(row) < 4 {
			return true
		}
		if row[0].String() == "table" && row[1].String() == "ItemTable" {
			itemRoot = int(row[3].Int)
			return false
		}
		return true
	}); err != nil {
		return nil, err
	}
	if itemRoot == 0 {
		return nil, errSQLite // 没有 ItemTable（不是 VS Code 的 state.vscdb）
	}

	var out []string
	if err := db.walkTable(itemRoot, 1, func(row sqliteRow) bool {
		if len(row) < 2 {
			return true
		}
		key := row[0].String()
		if !bytes.Contains([]byte(key), []byte("AI.agent.model.model_list_map")) {
			return true
		}
		val := row[1].String()
		if bytes.TrimSpace([]byte(val)) == nil {
			return true
		}
		out = append(out, val)
		return true
	}); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errSQLite
	}
	return out, nil
}

// TraeModelParseResult 模型目录解析结果
type TraeModelParseResult struct {
	OK      bool
	Error   string
	Models  []map[string]any
	Product string
}

// TraeParseModelMap 解析 model_list_map JSON（对应 PHP trae_parse_model_map）
//
// 同一账号可能并存多份；新版把档位放 reasoning_effort_options（常为 null），
// 老版放 reasoning_effort_config（有数据）。只取一份会拿到空壳，
// 因此逐份解析后按「分组 + 模型名」合并，同模型保留档位信息最全的那条。
func TraeParseModelMap(jsonDocs []string, _ []string) TraeModelParseResult {
	type entry struct {
		group string
		name  string
		data  map[string]any
		rank  int
	}
	merged := make(map[string]map[string]*entry)
	order := make([]string, 0, 8)
	product := ""

	for _, doc := range jsonDocs {
		var m map[string]any
		if sqliteJSONUnmarshal(doc, &m) != nil {
			continue
		}
		if p := strOf(m, "product"); p != "" && product == "" {
			product = p
		}
		for g, list := range m {
			arr, ok := list.([]any)
			if !ok {
				continue
			}
			if merged[g] == nil {
				merged[g] = make(map[string]*entry)
				order = append(order, g)
			}
			for _, item := range arr {
				e, ok := item.(map[string]any)
				if !ok {
					continue
				}
				name := stringsTrim(strOf(e, "name"))
				if name == "" {
					continue
				}
				rank := effortRank(e)
				if cur, exists := merged[g][name]; !exists || rank > cur.rank {
					merged[g][name] = &entry{group: g, name: name, data: e, rank: rank}
				}
			}
		}
	}

	out := make([]map[string]any, 0, 64)
	for _, g := range order {
		for _, name := range sortedKeys(merged[g]) {
			e := merged[g][name]
			item := map[string]any{
				"id":      e.name,
				"name":    e.name,
				"group":   g,
				"product": product,
			}
			if v, ok := e.data["reasoning"]; ok && v != nil {
				item["reasoning"] = v
			}
			if v, ok := e.data["reasoning_effort_options"]; ok && v != nil {
				item["reasoning_effort_options"] = v
			}
			if v, ok := e.data["reasoning_effort_config"]; ok && v != nil {
				item["reasoning_effort_config"] = v
			}
			if v, ok := e.data["display_name"]; ok {
				item["display_name"] = v
			}
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		return TraeModelParseResult{Error: "解析结果为空：model_list_map 里没有可用模型"}
	}
	return TraeModelParseResult{OK: true, Models: out, Product: product}
}

// effortRank 档位信息丰富度评分（用于多份合并时择优）
func effortRank(e map[string]any) int {
	rank := 0
	for _, k := range []string{"reasoning_effort_options", "reasoning_effort_config"} {
		v, ok := e[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case []any:
			rank += len(t) * 2
		case map[string]any:
			rank += len(t) * 2
		default:
			rank++
		}
	}
	if v, ok := e["reasoning"]; ok && v != nil {
		rank++
	}
	return rank
}

// TraeParseModelsSnapshot 解析 models.json（对应 PHP trae_parse_models_snapshot）
func TraeParseModelsSnapshot(raw string) TraeModelParseResult {
	var doc map[string]any
	if sqliteJSONUnmarshal(raw, &doc) != nil {
		return TraeModelParseResult{Error: "不是合法的 JSON：请上传 models.json 或 state.vscdb"}
	}
	// 可以是 {models:[...]} 或直接 [...]（包在 map 里时取 models 或 model_list_map）
	if arr, ok := doc["models"].([]any); ok {
		out := make([]map[string]any, 0, len(arr))
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		if len(out) == 0 {
			return TraeModelParseResult{Error: "models 数组为空"}
		}
		return TraeModelParseResult{OK: true, Models: out, Product: strOf(doc, "product")}
	}
	// 退化为 model_list_map 形式
	if _, ok := doc["model_list_map"]; ok {
		b, _ := sqliteJSONMarshal(doc["model_list_map"])
		return TraeParseModelMap([]string{string(b)}, nil)
	}
	return TraeModelParseResult{Error: "无法识别的 models.json 结构（需要 models 数组或 model_list_map）"}
}

// ---------------------------------------------------------------- 本地工具

// sqliteJSONUnmarshal 解析 JSON 字符串（避免与测试辅助同名）
func sqliteJSONUnmarshal(s string, v any) error {
	return json.Unmarshal([]byte(s), v)
}

// sqliteJSONMarshal 序列化 JSON（避免与测试辅助同名）
func sqliteJSONMarshal(v any) ([]byte, error) {
	return json.Marshal(v)
}

// stringsTrim 去首尾空白
func stringsTrim(s string) string {
	return strings.TrimSpace(s)
}

// sortedKeys 取 map 的键并按字典序返回（保证输出顺序稳定，便于比对）
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
