package mydb

import "errors"

// MySQL advisory locks belong to a connection. Close it on every exit,
// including lost replies, so a pooled connection can never retain the lock.
func (p *Pool) WithMigrationLock(fn func() error) error {
	cfg := p.cfg
	c, err := dial(cfg)
	if err != nil {
		return err
	}
	defer c.close()
	tx := Tx{c: c, p: p}
	for i := 0; i < 60; i++ {
		r, err := tx.QueryRow("SELECT CAST(GET_LOCK(CONCAT('ai:',LEFT(SHA2(DATABASE(),256),48)),1) AS CHAR) AS acquired")
		if err != nil {
			return err
		}
		if r["acquired"] == "1" {
			return fn()
		}
	}
	return errors.New("migration lock timed out")
}
