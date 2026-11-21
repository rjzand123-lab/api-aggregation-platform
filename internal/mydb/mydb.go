// Package mydb 实现零依赖的 MySQL 客户端（文本协议 + COM_QUERY）。
//
// 为什么手写而不是引 github.com/go-sql-driver/mysql：
// 本项目要求 0 外部依赖。服务器为 MySQL 5.7 + mysql_native_password，
// 该认证只需 SHA1（标准库 crypto/sha1 已具备），协议本身是公开文档格式，
// 因此手写可控且无供应链风险。
//
// 支持：
//   - 握手 v10 + HandshakeResponse41
//   - mysql_native_password 认证
//   - COM_QUERY 文本协议，? 占位符参数化（严格转义，杜绝注入）
//   - 结果集按列类型还原为 Go 原生类型（int64/float64/string/[]byte/nil），
//     与 PHP 8 PDO(ATTR_EMULATE_PREPARES=false) 的原生类型行为对齐
//   - COM_PING 保活、连接池
//
// 不支持（当前项目未使用）：多语句、COM_STMT_PREPARE 二进制协议、SSL。
package mydb

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// 能力位
const (
	clientLongPassword    uint32 = 0x00000001
	clientFoundRows       uint32 = 0x00000002
	clientLongFlag        uint32 = 0x00000004
	clientConnectWithDB   uint32 = 0x00000008
	clientProtocol41      uint32 = 0x00000200
	clientTransactions    uint32 = 0x00002000
	clientSecureConn      uint32 = 0x00008000
	clientMultiResults    uint32 = 0x00020000
	clientPluginAuth      uint32 = 0x00080000
	clientPluginAuthLenEn uint32 = 0x00200000
)

// 命令
const (
	comQuit = 0x01
	comPing = 0x0e
	comQuery = 0x03
)

// 列类型
const (
	typeDecimal    = 0x00
	typeTiny       = 0x01
	typeShort      = 0x02
	typeLong       = 0x03
	typeFloat      = 0x04
	typeDouble     = 0x05
	typeNull       = 0x06
	typeTimestamp  = 0x07
	typeLongLong   = 0x08
	typeInt24      = 0x09
	typeDate       = 0x0a
	typeTime       = 0x0b
	typeDateTime   = 0x0c
	typeYear       = 0x0d
	typeNewDate    = 0x0e
	typeVarChar    = 0x0f
	typeBit        = 0x10
	typeJSON       = 0xf5
	typeNewDecimal = 0xf6
	typeEnum       = 0xf7
	typeSet        = 0xf8
	typeTinyBlob   = 0xf9
	typeMediumBlob = 0xfa
	typeLongBlob   = 0xfb
	typeBlob       = 0xfc
	typeVarString  = 0xfd
	typeString     = 0xfe
	typeGeometry   = 0xff
)

// Config 连接配置
type Config struct {
	Host     string
	Port     int
	User     string
	Pass     string
	DBName   string
	Charset  uint8         // 默认 45 = utf8mb4_general_ci
	Timeout  time.Duration // 连接与读写超时，默认 5s
	PoolSize int           // 连接池上限，默认 16
}

// ErrNoRows 无结果
var ErrNoRows = errors.New("mydb: no rows")

// Conn 单条连接
type Conn struct {
	nc    net.Conn
	r     *bufio.Reader
	seq   uint8
	bad   bool
	addr  string
	build Config
}

// Open 建立连接池（懒加载，首次查询才真正连接）
func Open(cfg Config) *Pool {
	if cfg.Charset == 0 {
		cfg.Charset = 45 // utf8mb4_general_ci
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.PoolSize <= 0 {
		cfg.PoolSize = 16
	}
	return &Pool{cfg: cfg, max: cfg.PoolSize, sem: make(chan struct{}, cfg.PoolSize)}
}

// Query 执行查询，返回行集合
func (p *Pool) Query(sql string, args ...any) ([]map[string]any, error) {
	c, err := p.get()
	if err != nil {
		return nil, err
	}
	rows, err := c.query(expand(sql, args...))
	if err != nil {
		c.markIfBroken(err)
	}
	p.put(c)
	return rows, err
}

// QueryRow 取第一行；无行返回 ErrNoRows
func (p *Pool) QueryRow(sql string, args ...any) (map[string]any, error) {
	rows, err := p.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNoRows
	}
	return rows[0], nil
}

// Exec 执行写语句，返回影响行数与自增 ID
func (p *Pool) Exec(sql string, args ...any) (int64, int64, error) {
	c, err := p.get()
	if err != nil {
		return 0, 0, err
	}
	affected, lastID, err := c.exec(expand(sql, args...))
	if err != nil {
		c.markIfBroken(err)
	}
	p.put(c)
	return affected, lastID, err
}

// Run 在同一连接上顺序执行多条语句（供迁移脚本使用）
func (p *Pool) Run(stmts ...string) error {
	c, err := p.get()
	if err != nil {
		return err
	}
	for _, s := range stmts {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, _, err := c.exec(s); err != nil {
			c.markIfBroken(err)
			p.put(c)
			return err
		}
	}
	p.put(c)
	return nil
}

// Tx 在单连接上执行事务
func (p *Pool) Tx(fn func(tx *Tx) error) error {
	c, err := p.get()
	if err != nil {
		return err
	}
	if _, _, err := c.exec("START TRANSACTION"); err != nil {
		p.put(c)
		return err
	}
	tx := &Tx{c: c}
	if err := fn(tx); err != nil {
		if _, _, e2 := c.exec("ROLLBACK"); e2 != nil {
			c.bad = true
		}
		p.put(c)
		return err
	}
	if _, _, err := c.exec("COMMIT"); err != nil {
		c.bad = true
		p.put(c)
		return err
	}
	p.put(c)
	return nil
}

// Tx 事务句柄
type Tx struct{ c *Conn }

// Query 事务内查询
func (t *Tx) Query(sql string, args ...any) ([]map[string]any, error) {
	return t.c.query(expand(sql, args...))
}

// QueryRow 事务内取首行
func (t *Tx) QueryRow(sql string, args ...any) (map[string]any, error) {
	rows, err := t.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNoRows
	}
	return rows[0], nil
}

// Exec 事务内写
func (t *Tx) Exec(sql string, args ...any) (int64, int64, error) {
	return t.c.exec(expand(sql, args...))
}

// ---------------------------------------------------------------- 连接与握手

func dial(cfg Config) (*Conn, error) {
	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))
	nc, err := net.DialTimeout("tcp", addr, cfg.Timeout)
	if err != nil {
		return nil, err
	}
	c := &Conn{nc: nc, r: bufio.NewReaderSize(nc, 32*1024), addr: addr, build: cfg}
	if err := c.handshake(); err != nil {
		nc.Close()
		return nil, err
	}
	return c, nil
}

func (c *Conn) close() {
	if c.nc != nil {
		_ = c.nc.Close()
		c.nc = nil
	}
}

func (c *Conn) markIfBroken(err error) {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		c.bad = true
		return
	}
	var ne net.Error
	if errors.As(err, &ne) {
		c.bad = true
	}
}

func (c *Conn) handshake() error {
	pkt, err := c.readPacket()
	if err != nil {
		return err
	}
	if len(pkt) > 0 && pkt[0] == 0xff {
		return parseErr(pkt)
	}
	// ---- 解析 HandshakeV10 ----
	if len(pkt) < 33 {
		return errors.New("mydb: short handshake")
	}
	p := 1
	// server version
	idx := indexByte(pkt, p, 0)
	if idx < 0 {
		return errors.New("mydb: bad handshake version")
	}
	p = idx + 1
	p += 4 // thread id
	salt := make([]byte, 0, 20)
	salt = append(salt, pkt[p:p+8]...)
	p += 8
	p++ // filler
	capsLo := uint32(pkt[p]) | uint32(pkt[p+1])<<8
	p += 2
	if p >= len(pkt) {
		return errors.New("mydb: server too old (no protocol 4.1)")
	}
	p++                    // charset
	p += 2                 // status
	capsHi := uint32(pkt[p]) | uint32(pkt[p+1])<<8
	p += 2
	caps := capsLo | capsHi<<16
	authLen := 0
	if p < len(pkt) {
		authLen = int(pkt[p])
		p++
	}
	p += 10 // reserved
	rest := authLen - 8 - 1
	if rest < 13 {
		rest = 13
	}
	if p+rest > len(pkt) {
		rest = len(pkt) - p
	}
	if rest > 0 {
		s := pkt[p : p+rest]
		salt = append(salt, trimNul(s)...)
		p += rest
	}
	plugin := "mysql_native_password"
	if caps&clientPluginAuth != 0 && p < len(pkt) {
		e := indexByte(pkt, p, 0)
		if e < 0 {
			e = len(pkt)
		}
		if e > p {
			plugin = string(pkt[p:e])
		}
	}
	if plugin != "mysql_native_password" {
		return fmt.Errorf("mydb: unsupported auth plugin %q", plugin)
	}
	if len(salt) > 20 {
		salt = salt[:20]
	}

	// ---- HandshakeResponse41 ----
	flags := clientLongPassword | clientFoundRows | clientLongFlag |
		clientProtocol41 | clientTransactions | clientSecureConn |
		clientMultiResults | clientPluginAuth
	if c.build.DBName != "" && caps&clientConnectWithDB != 0 {
		flags |= clientConnectWithDB
	}
	authResp := nativePassword(c.build.Pass, salt)

	buf := make([]byte, 0, 128)
	buf = appendU32(buf, flags)
	buf = appendU32(buf, 16*1024*1024) // max packet
	buf = append(buf, c.build.Charset)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, []byte(c.build.User)...)
	buf = append(buf, 0)
	buf = append(buf, byte(len(authResp)))
	buf = append(buf, authResp...)
	if flags&clientConnectWithDB != 0 {
		buf = append(buf, []byte(c.build.DBName)...)
		buf = append(buf, 0)
	}
	buf = append(buf, []byte(plugin)...)
	buf = append(buf, 0)

	c.seq = 1
	if err := c.writePacket(buf); err != nil {
		return err
	}
	if err := c.finishAuth(salt); err != nil {
		return err
	}
	// 统一连接字符集为 utf8mb4，避免中文/emoji 乱码
	if _, _, err := c.exec("SET NAMES utf8mb4"); err != nil {
		return err
	}
	return nil
}

func (c *Conn) finishAuth(salt []byte) error {
	for {
		pkt, err := c.readPacket()
		if err != nil {
			return err
		}
		if len(pkt) == 0 {
			return errors.New("mydb: empty auth packet")
		}
		switch pkt[0] {
		case 0x00: // OK
			return nil
		case 0xff:
			return parseErr(pkt)
		case 0xfe: // AuthSwitchRequest
			// 服务器要求切换认证方式
			p := 1
			e := indexByte(pkt, p, 0)
			if e < 0 {
				return errors.New("mydb: bad auth switch")
			}
			plugin := string(pkt[p:e])
			p = e + 1
			newSalt := trimNul(pkt[p:])
			if len(newSalt) > 20 {
				newSalt = newSalt[:20]
			}
			if plugin != "mysql_native_password" {
				return fmt.Errorf("mydb: unsupported auth switch %q", plugin)
			}
			resp := nativePassword(c.build.Pass, newSalt)
			if err := c.writePacket(resp); err != nil {
				return err
			}
			continue
		default:
			return fmt.Errorf("mydb: unexpected auth packet 0x%02x", pkt[0])
		}
	}
}

// nativePassword 计算 mysql_native_password 应答：
// SHA1(pwd) XOR SHA1(scramble + SHA1(SHA1(pwd)))
func nativePassword(pass string, salt []byte) []byte {
	if pass == "" {
		return nil
	}
	h1 := sha1sum([]byte(pass))
	h2 := sha1sum(h1)
	h3 := sha1sum(append(append([]byte{}, salt...), h2...))
	out := make([]byte, len(h1))
	for i := range h1 {
		out[i] = h1[i] ^ h3[i]
	}
	return out
}

// ---------------------------------------------------------------- 包读写

func (c *Conn) readPacket() ([]byte, error) {
	_ = c.nc.SetReadDeadline(time.Now().Add(c.build.Timeout))
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(c.r, hdr); err != nil {
		return nil, err
	}
	n := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
	c.seq = hdr[3] + 1
	if n == 0 {
		return []byte{}, nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(c.r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func (c *Conn) writePacket(payload []byte) error {
	_ = c.nc.SetWriteDeadline(time.Now().Add(c.build.Timeout))
	hdr := []byte{
		byte(len(payload)), byte(len(payload) >> 8), byte(len(payload) >> 16), c.seq,
	}
	if _, err := c.nc.Write(append(hdr, payload...)); err != nil {
		return err
	}
	c.seq++
	return nil
}

// ---------------------------------------------------------------- 查询执行

func (c *Conn) exec(sql string) (int64, int64, error) {
	c.seq = 0 // 每条新命令的序列号必须从 0 开始
	pkt := append([]byte{comQuery}, []byte(sql)...)
	if err := c.writePacket(pkt); err != nil {
		return 0, 0, err
	}
	res, err := c.readResult()
	if err != nil {
		return 0, 0, err
	}
	return res.affected, res.lastID, nil
}

func (c *Conn) query(sql string) ([]map[string]any, error) {
	c.seq = 0 // 每条新命令的序列号必须从 0 开始
	pkt := append([]byte{comQuery}, []byte(sql)...)
	if err := c.writePacket(pkt); err != nil {
		return nil, err
	}
	res, err := c.readResult()
	if err != nil {
		return nil, err
	}
	return res.rows, nil
}

type result struct {
	affected int64
	lastID   int64
	rows     []map[string]any
}

func (c *Conn) readResult() (*result, error) {
	first, err := c.readPacket()
	if err != nil {
		return nil, err
	}
	if len(first) == 0 {
		return nil, errors.New("mydb: empty response")
	}
	switch first[0] {
	case 0x00: // OK
		affected, lastID, _, _, _ := parseOK(first)
		return &result{affected: affected, lastID: lastID}, nil
	case 0xff:
		return nil, parseErr(first)
	case 0xfb: // LOCAL INFILE —— 不使用
		return nil, errors.New("mydb: local infile not supported")
	}

	// ---- 结果集 ----
	ncol, _, err := readLenEnc(first, 0)
	if err != nil {
		return nil, err
	}
	cols := make([]string, ncol)
	types := make([]byte, ncol)
	flags := make([]uint16, ncol)
	for i := 0; i < ncol; i++ {
		def, err := c.readPacket()
		if err != nil {
			return nil, err
		}
		name, t, fl, err := parseColumnDef(def)
		if err != nil {
			return nil, err
		}
		cols[i] = name
		types[i] = t
		flags[i] = fl
	}
	// EOF（未启用 DEPRECATE_EOF）
	if err := c.skipEOF(); err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, 16)
	for {
		pkt, err := c.readPacket()
		if err != nil {
			return nil, err
		}
		if len(pkt) > 0 && pkt[0] == 0xfe && len(pkt) < 9 {
			break // EOF = 行结束
		}
		if len(pkt) > 0 && pkt[0] == 0xff {
			return nil, parseErr(pkt)
		}
		row := make(map[string]any, ncol)
		p := 0
		for i := 0; i < ncol; i++ {
			if p >= len(pkt) {
				break
			}
			if pkt[p] == 0xfb { // NULL
				row[cols[i]] = nil
				p++
				continue
			}
			n, consumed, err := readLenEnc(pkt, p)
			if err != nil {
				return nil, err
			}
			p += consumed
			if p+n > len(pkt) {
				n = len(pkt) - p
			}
			raw := pkt[p : p+n]
			p += n
			row[cols[i]] = convertValue(raw, types[i], flags[i])
		}
		rows = append(rows, row)
	}
	return &result{rows: rows}, nil
}

func (c *Conn) skipEOF() error {
	pkt, err := c.readPacket()
	if err != nil {
		return err
	}
	if len(pkt) > 0 && pkt[0] == 0xff {
		return parseErr(pkt)
	}
	return nil
}

func parseColumnDef(pkt []byte) (string, byte, uint16, error) {
	if len(pkt) < 6 {
		return "", 0, 0, errors.New("mydb: short column def")
	}
	p := 0
	for i := 0; i < 4; i++ { // catalog(0x03 'def'), schema, table, org_table
		n, consumed, err := readLenEnc(pkt, p)
		if err != nil {
			return "", 0, 0, err
		}
		p += consumed + n
	}
	// name
	n, consumed, err := readLenEnc(pkt, p)
	if err != nil {
		return "", 0, 0, err
	}
	p += consumed
	if p+n > len(pkt) {
		return "", 0, 0, errors.New("mydb: bad column name")
	}
	name := string(pkt[p : p+n])
	p += n
	// org_name
	n2, consumed2, err := readLenEnc(pkt, p)
	if err != nil {
		return "", 0, 0, err
	}
	p += consumed2 + n2
	p++ // 0x0c 长度标记
	if p >= len(pkt) {
		return name, typeString, 0, nil
	}
	p += 2 // charset
	p += 4 // column length
	if p >= len(pkt) {
		return name, typeString, 0, nil
	}
	colType := pkt[p]
	p++
	if p+2 <= len(pkt) {
		fl := uint16(pkt[p]) | uint16(pkt[p+1])<<8
		return name, colType, fl, nil
	}
	return name, colType, 0, nil
}

func parseOK(pkt []byte) (affected int64, lastID int64, status uint16, warnings uint16, msg string) {
	p := 1
	a, c1, _ := readLenEnc(pkt, p)
	p += c1
	l, c2, _ := readLenEnc(pkt, p)
	p += c2
	if p+2 <= len(pkt) {
		status = uint16(pkt[p]) | uint16(pkt[p+1])<<8
		p += 2
	}
	if p+2 <= len(pkt) {
		warnings = uint16(pkt[p]) | uint16(pkt[p+1])<<8
		p += 2
	}
	if p < len(pkt) {
		msg = string(pkt[p:])
	}
	return int64(a), int64(l), status, warnings, msg
}

func parseErr(pkt []byte) error {
	if len(pkt) < 3 {
		return errors.New("mydb: malformed error packet")
	}
	code := int(uint16(pkt[1]) | uint16(pkt[2])<<8)
	msg := ""
	if len(pkt) > 3 {
		s := pkt[3:]
		if len(s) > 6 && s[0] == '#' {
			s = s[6:]
		}
		msg = string(s)
	}
	return &Err{Code: code, Message: msg}
}

// Err MySQL 服务端错误
type Err struct {
	Code    int
	Message string
}

func (e *Err) Error() string {
	return fmt.Sprintf("mydb: error %d: %s", e.Code, e.Message)
}

// ---------------------------------------------------------------- 编码工具

func readLenEnc(b []byte, p int) (int, int, error) {
	if p >= len(b) {
		return 0, 0, io.ErrUnexpectedEOF
	}
	switch b[p] {
	case 0xfc:
		if p+3 > len(b) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		return int(b[p+1]) | int(b[p+2])<<8, 3, nil
	case 0xfd:
		if p+4 > len(b) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		return int(b[p+1]) | int(b[p+2])<<8 | int(b[p+3])<<16, 4, nil
	case 0xfe:
		if p+9 > len(b) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		v := uint64(0)
		for i := 0; i < 8; i++ {
			v |= uint64(b[p+1+i]) << (8 * i)
		}
		return int(v), 9, nil
	case 0xfb:
		return 0, 1, nil
	default:
		return int(b[p]), 1, nil
	}
}

func appendU32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func indexByte(b []byte, from int, target byte) int {
	for i := from; i < len(b); i++ {
		if b[i] == target {
			return i
		}
	}
	return -1
}

func trimNul(b []byte) []byte {
	for i, v := range b {
		if v == 0 {
			return b[:i]
		}
	}
	return b
}

// convertValue 按列类型还原为原生 Go 值（对齐 PHP 8 PDO 原生类型）
func convertValue(raw []byte, colType byte, flags uint16) any {
	// BLOB 标记 + 非二进制字符集 → 仍按字符串
	switch colType {
	case typeTiny, typeShort, typeLong, typeLongLong, typeInt24, typeYear:
		return parseInt(raw)
	case typeFloat, typeDouble:
		return parseFloat(raw)
	case typeDecimal, typeNewDecimal:
		return string(raw) // 精确小数保持字符串，交由业务层定点处理
	case typeDate, typeNewDate, typeDateTime, typeTimestamp, typeTime:
		return string(raw)
	case typeBit:
		if len(raw) == 1 {
			return int64(raw[0])
		}
		return raw
	case typeJSON:
		return string(raw)
	default:
		return string(raw)
	}
}

func parseInt(b []byte) any {
	s := string(b)
	if s == "" {
		return int64(0)
	}
	if v, err := parseIntStrict(s); err == nil {
		return v
	}
	return s
}

func parseFloat(b []byte) any {
	s := string(b)
	if s == "" {
		return float64(0)
	}
	if v, err := parseFloatStrict(s); err == nil {
		return v
	}
	return s
}

// ---------------------------------------------------------------- 参数化

// expand 把 ? 占位符替换为转义后的字面量（文本协议没有参数绑定，只能严格转义）
func expand(sql string, args ...any) string {
	if len(args) == 0 {
		return sql
	}
	var sb strings.Builder
	sb.Grow(len(sql) + 32*len(args))
	ai := 0
	inStr := byte(0)
	for i := 0; i < len(sql); i++ {
		ch := sql[i]
		if inStr != 0 {
			sb.WriteByte(ch)
			if ch == '\\' && i+1 < len(sql) {
				i++
				sb.WriteByte(sql[i])
				continue
			}
			if ch == inStr {
				inStr = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			inStr = ch
			sb.WriteByte(ch)
		case '?':
			if ai < len(args) {
				sb.WriteString(sqlLiteral(args[ai]))
				ai++
			} else {
				sb.WriteByte(ch)
			}
		default:
			sb.WriteByte(ch)
		}
	}
	return sb.String()
}

// sqlLiteral 生成安全的 SQL 字面量
func sqlLiteral(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if x {
			return "1"
		}
		return "0"
	case int:
		return itoa(int64(x))
	case int8:
		return itoa(int64(x))
	case int16:
		return itoa(int64(x))
	case int32:
		return itoa(int64(x))
	case int64:
		return itoa(x)
	case uint:
		return utoa(uint64(x))
	case uint8:
		return utoa(uint64(x))
	case uint16:
		return utoa(uint64(x))
	case uint32:
		return utoa(uint64(x))
	case uint64:
		return utoa(x)
	case float32:
		return ftoa(float64(x))
	case float64:
		return ftoa(x)
	case string:
		return quote(x)
	case []byte:
		return quote(string(x))
	default:
		return quote(fmt.Sprint(x))
	}
}

// quote 转义字符串。按 MySQL 规则处理：\ ' " NUL LF CR Ctrl-Z
// 反斜杠必须逐字符转义，否则宽字节多引号注入可绕过（历史经典漏洞）
func quote(s string) string {
	var sb strings.Builder
	sb.Grow(len(s) + 2)
	sb.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case 0:
			sb.WriteString(`\0`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\\':
			sb.WriteString(`\\`)
		case '\'':
			sb.WriteString(`\'`)
		case '"':
			sb.WriteString(`\"`)
		case 0x1a:
			sb.WriteString(`\Z`)
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte('\'')
	return sb.String()
}
