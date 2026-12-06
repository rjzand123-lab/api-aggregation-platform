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
	// 统计旁路先于取连接：池满/连不上也算一次「访问尝试」，
	// 频率统计要的是需求而不是成功数（hook 未注册时只有一次原子读）。
	s := expand(sql, args...)
	p.noteSQL(s, false)
	c, err := p.get()
	if err != nil {
		return nil, err
	}
	rows, err := c.query(s)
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
	s := expand(sql, args...)
	p.noteSQL(s, true)
	c, err := p.get()
	if err != nil {
		return 0, 0, err
	}
	affected, lastID, err := c.exec(s)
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
