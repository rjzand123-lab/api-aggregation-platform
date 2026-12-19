// 本文件由 mydb.go 按职责拆分而来（原文件超 200 行硬上限）。
package mydb

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
)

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
	tx := &Tx{c: c, p: p}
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
//
// p 是归属池，只用于统计回调（见 statshook.go）；手工构造的 Tx 留 nil 也不会
// 影响任何行为，只是不计入统计。
type Tx struct {
	c *Conn
	p *Pool
}

// Query 事务内查询
func (t *Tx) Query(sql string, args ...any) ([]map[string]any, error) {
	s := expand(sql, args...)
	noteTxSQL(t, s, false)
	return t.c.query(s)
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
	s := expand(sql, args...)
	noteTxSQL(t, s, true)
	return t.c.exec(s)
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
