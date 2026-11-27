package sqliteiface

import "bnema.dev/purego-sqlite/sqlite"

// Wrap adapts c to DB without changing ownership of the connection.
// If c is nil, Wrap returns nil.
func Wrap(c *sqlite.Conn) DB {
	if c == nil {
		return nil
	}
	return conn{c}
}

type conn struct{ *sqlite.Conn }

func (c conn) Prepare(sql string) (Stmt, error) {
	s, err := c.Conn.Prepare(sql)
	if err != nil {
		return nil, err
	}
	return stmt{s}, nil
}

func (c conn) Exec(sql string, args ...any) (Result, error) {
	r, err := c.Conn.Exec(sql, args...)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (c conn) Query(sql string, args ...any) (Rows, error) {
	r, err := c.Conn.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	return r, nil
}

type stmt struct{ *sqlite.Stmt }

func (s stmt) Exec(args ...any) (Result, error) {
	r, err := s.Stmt.Exec(args...)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s stmt) Query(args ...any) (Rows, error) {
	r, err := s.Stmt.Query(args...)
	if err != nil {
		return nil, err
	}
	return r, nil
}
