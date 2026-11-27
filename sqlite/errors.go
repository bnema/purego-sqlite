package sqlite

import (
	"fmt"

	"bnema.dev/purego-sqlite/internal/capi"
)

// Error represents a SQLite error with a result code and message.
type Error struct {
	// Code is the SQLite result code.
	Code int
	// Msg is the SQLite error message.
	Msg string
}

// Error formats the SQLite message and result code.
func (e *Error) Error() string {
	return fmt.Sprintf("sqlite3: %s (%d)", e.Msg, e.Code)
}

// Is reports whether target is a non-nil *Error with exactly the same SQLite
// result code. It ignores messages and does not mask extended result codes.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return e != nil && ok && t != nil && e.Code == t.Code
}

// Common SQLite error sentinels for use with errors.Is.
var (
	// ErrBusy indicates that the database is locked.
	ErrBusy = &Error{Code: capi.SQLITE_BUSY, Msg: "database is locked"}
	// ErrLocked indicates that a database table is locked.
	ErrLocked = &Error{Code: capi.SQLITE_LOCKED, Msg: "database table is locked"}
	// ErrNoMem indicates that SQLite ran out of memory.
	ErrNoMem = &Error{Code: capi.SQLITE_NOMEM, Msg: "out of memory"}
	// ErrReadonly indicates an attempt to write a read-only database.
	ErrReadonly = &Error{Code: capi.SQLITE_READONLY, Msg: "attempt to write a readonly database"}
)
