package sqlite

import (
	"math"
	"unsafe"
)

// Helpers used by the generated wrappers in *_gen.go.

var errConnClosed = &Error{Code: SQLITE_MISUSE, Msg: "connection is closed"}

// handle returns the open sqlite3* handle.
func (db *Conn) handle() (unsafe.Pointer, error) {
	if db == nil || db.ptr == nil {
		return nil, errConnClosed
	}
	return db.ptr, nil
}

// handle returns the open sqlite3_stmt* handle of a statement whose
// connection is still open.
func (s *Stmt) handle() (unsafe.Pointer, error) {
	if s == nil || s.ptr == nil || s.db == nil || s.db.ptr == nil {
		return nil, errStmtClosed
	}
	return s.ptr, nil
}

// lastError creates an Error from the last SQLite error on the statement's connection.
func (s *Stmt) lastError(rc int32) error {
	return s.db.lastError(rc)
}

// int32Arg converts a Go int to C int, reporting whether it fits.
func int32Arg(v int) (int32, bool) {
	if v < math.MinInt32 || v > math.MaxInt32 {
		return 0, false
	}
	return int32(v), true
}

// clampInt32 converts a Go int to C int, saturating out-of-range values so
// SQLite sees them as out of range rather than as a wrapped valid value.
func clampInt32(v int) int32 {
	return int32(max(math.MinInt32, min(v, math.MaxInt32)))
}

func argRangeError(name string) error {
	return &Error{Code: SQLITE_RANGE, Msg: "argument " + name + " out of range"}
}
