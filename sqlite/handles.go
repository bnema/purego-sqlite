package sqlite

import (
	"math"
	"unsafe"
)

// Helpers used by the generated wrappers in *_gen.go.

func errConnClosed() error { return &Error{Code: SQLITE_MISUSE, Msg: "connection is closed"} }

// handle returns the open sqlite3* handle.
func (db *Conn) handle() (unsafe.Pointer, error) {
	if db == nil || db.ptr == nil {
		return nil, errConnClosed()
	}
	return db.ptr, nil
}

// handle returns the open sqlite3_stmt* handle of a statement whose
// connection is still open.
func (s *Stmt) handle() (unsafe.Pointer, error) {
	if s == nil || s.ptr == nil || s.db == nil || s.db.ptr == nil {
		return nil, errStmtClosed()
	}
	return s.ptr, nil
}

// lastError creates an Error from the last SQLite error on the statement's connection.
func (s *Stmt) lastError(rc int32) error {
	return s.db.lastError(rc)
}

// Conn returns the connection that prepared the statement.
func (s *Stmt) Conn() *Conn {
	if s == nil {
		return nil
	}
	return s.db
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

// uint64Arg converts a non-negative Go int to C sqlite3_uint64.
func uint64Arg(v int) (uint64, bool) {
	if v < 0 {
		return 0, false
	}
	return uint64(v), true
}

// emptyBuffer is a valid address for zero-length buffers, which SQLite must
// see as non-NULL to bind an empty blob rather than NULL.
var emptyBuffer byte

// bytesPtr returns the address of b's first byte: nil for a nil slice and a
// static byte for an empty non-nil slice.
func bytesPtr(b []byte) unsafe.Pointer {
	switch {
	case b == nil:
		return nil
	case len(b) == 0:
		return unsafe.Pointer(&emptyBuffer)
	}
	return unsafe.Pointer(&b[0])
}

func argRangeError(name string) error {
	return &Error{Code: SQLITE_RANGE, Msg: "argument " + name + " out of range"}
}

func bufferTooBig() error {
	return &Error{Code: SQLITE_TOOBIG, Msg: "buffer length exceeds the maximum of 2147483647 bytes"}
}
