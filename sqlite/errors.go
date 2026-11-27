package sqlite

import "fmt"

// SQLite result codes.
const (
	sqliteOK   = 0
	sqliteRow  = 100
	sqliteDone = 101
)

// SQLite column type codes.
const (
	sqliteInteger = 1
	sqliteFloat   = 2
	sqliteText    = 3
	sqliteBlob    = 4
	sqliteNull    = 5
)

// SQLite open flags.
const (
	sqliteOpenReadWrite = 0x00000002
	sqliteOpenCreate    = 0x00000004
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

// Is reports whether the error has the given SQLite result code.
func (e *Error) Is(target error) bool {
	if t, ok := target.(*Error); ok {
		return e.Code == t.Code
	}
	return false
}

// Common SQLite error sentinels for use with errors.Is.
var (
	// ErrBusy indicates that the database is locked.
	ErrBusy = &Error{Code: 5, Msg: "database is locked"}
	// ErrLocked indicates that a database table is locked.
	ErrLocked = &Error{Code: 6, Msg: "database table is locked"}
	// ErrNoMem indicates that SQLite ran out of memory.
	ErrNoMem = &Error{Code: 7, Msg: "out of memory"}
	// ErrReadonly indicates an attempt to write a read-only database.
	ErrReadonly = &Error{Code: 8, Msg: "attempt to write a readonly database"}
)
