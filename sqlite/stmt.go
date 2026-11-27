package sqlite

import (
	"errors"
	"fmt"
	"math"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

// sqliteTransientVal is the SQLITE_TRANSIENT destructor sentinel value:
// (sqlite3_destructor_type)(-1). SQLite treats this as "make a private copy".
// We store the raw uintptr to avoid a go-vet false positive on the conversion
// from integer to unsafe.Pointer (which is intentional for this sentinel).
//
//nolint:gosec
var sqliteTransientVal = ^uintptr(0)

// sqliteTransient returns the SQLITE_TRANSIENT destructor as unsafe.Pointer.
//
//go:nosplit
func sqliteTransient() unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&sqliteTransientVal)) }

// Stmt is a prepared SQLite statement. A Stmt must not be copied.
// Close its Rows before closing the Stmt, and close the Stmt before its Conn.
type Stmt struct {
	noCopy   noCopy
	db       *Conn
	ptr      unsafe.Pointer // sqlite3_stmt* handle
	numInput int
}

var errStmtClosed = errors.New("sqlite3: statement is closed")

// Exec executes the prepared statement with the given arguments.
func (s *Stmt) Exec(args ...any) (*Result, error) {
	if err := s.bind(args); err != nil {
		return nil, err
	}
	// A read-only query can yield rows indefinitely. Only step it once.
	// Writes with RETURNING must run to completion to detect late errors.
	readOnly := capi.Sqlite3StmtReadonly(s.ptr) != 0
	for {
		rc := capi.Sqlite3Step(s.ptr)
		if rc == capi.SQLITE_DONE {
			break
		}
		if rc != capi.SQLITE_ROW {
			return nil, s.db.lastError(rc)
		}
		if readOnly {
			break
		}
	}
	if rc := capi.Sqlite3Reset(s.ptr); rc != capi.SQLITE_OK {
		return nil, s.db.lastError(rc)
	}
	lastID := capi.Sqlite3LastInsertRowid(s.db.ptr)
	changes := capi.Sqlite3Changes(s.db.ptr)
	return &Result{lastID: lastID, changes: int64(changes)}, nil
}

// Query executes the prepared statement and returns rows.
func (s *Stmt) Query(args ...any) (*Rows, error) {
	if err := s.bind(args); err != nil {
		return nil, err
	}
	return &Rows{
		stmt:      s,
		ownsStmt:  false,
		exhausted: false,
	}, nil
}

// NumInput returns the number of bind parameters.
func (s *Stmt) NumInput() int {
	return s.numInput
}

// Close finalizes the prepared statement.
func (s *Stmt) Close() error {
	if s == nil || s.ptr == nil {
		return nil
	}
	rc := capi.Sqlite3Finalize(s.ptr)
	s.ptr = nil
	if rc != capi.SQLITE_OK {
		if s.db.ptr == nil {
			return &Error{Code: int(rc), Msg: "failed to finalize statement"}
		}
		return s.db.lastError(rc)
	}
	return nil
}

// bind binds arguments to the prepared statement. SQLite uses 1-based indices.
func (s *Stmt) bind(args []any) error {
	if s == nil || s.ptr == nil || s.db.ptr == nil {
		return errStmtClosed
	}
	if len(args) != s.NumInput() {
		return fmt.Errorf("sqlite3: expected %d arguments, got %d", s.NumInput(), len(args))
	}
	// Reset returns the previous step error, if any, but still resets the statement.
	capi.Sqlite3Reset(s.ptr)
	if rc := capi.Sqlite3ClearBindings(s.ptr); rc != capi.SQLITE_OK {
		return s.db.lastError(rc)
	}

	for i, arg := range args {
		idx := int32(i + 1) // SQLite bind indices are 1-based
		var rc int32
		switch v := arg.(type) {
		case nil:
			rc = capi.Sqlite3BindNull(s.ptr, idx)
		case int:
			rc = capi.Sqlite3BindInt64(s.ptr, idx, int64(v))
		case int32:
			rc = capi.Sqlite3BindInt64(s.ptr, idx, int64(v))
		case int64:
			rc = capi.Sqlite3BindInt64(s.ptr, idx, v)
		case float64:
			rc = capi.Sqlite3BindDouble(s.ptr, idx, v)
		case float32:
			rc = capi.Sqlite3BindDouble(s.ptr, idx, float64(v))
		case bool:
			var n int64
			if v {
				n = 1
			}
			rc = capi.Sqlite3BindInt64(s.ptr, idx, n)
		case string:
			if len(v) > math.MaxInt32 {
				return fmt.Errorf("text too large (%d bytes)", len(v))
			}
			rc = capi.Sqlite3BindText(s.ptr, idx, v, int32(len(v)), sqliteTransient())
		case []byte:
			if len(v) == 0 {
				rc = capi.Sqlite3BindZeroblob(s.ptr, idx, 0)
			} else {
				if len(v) > math.MaxInt32 {
					return fmt.Errorf("blob too large (%d bytes)", len(v))
				}
				rc = capi.Sqlite3BindBlob(s.ptr, idx, unsafe.Pointer(&v[0]), int32(len(v)), sqliteTransient())
			}
		default:
			return fmt.Errorf("sqlite3: unsupported bind type %T at index %d", arg, i)
		}
		if rc != capi.SQLITE_OK {
			return s.db.lastError(rc)
		}
	}
	return nil
}
