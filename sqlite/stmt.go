package sqlite

import (
	"fmt"
	"math"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

// transientDestructor is SQLITE_TRANSIENT, which tells SQLite to copy the input.
const transientDestructor = ^uintptr(0)

// Stmt is a prepared SQLite statement. A Stmt must not be copied.
// Close its Rows before closing the Stmt, and close the Stmt before its Conn.
type Stmt struct {
	noCopy   noCopy
	db       *Conn
	ptr      unsafe.Pointer // sqlite3_stmt* handle
	numInput int
	hasRow   bool
}

func errStmtClosed() error { return &Error{Code: SQLITE_MISUSE, Msg: "statement is closed"} }

// Step advances the statement using its current bindings. It returns true
// when a row is available and false, nil when execution is complete.
func (s *Stmt) Step() (row bool, err error) {
	ptr, err := s.handle()
	if err != nil {
		return false, err
	}
	row, err = s.step(ptr)
	s.hasRow = row
	return row, err
}

// step is shared by direct stepping, Exec, and query iteration.
func (s *Stmt) step(ptr unsafe.Pointer) (bool, error) {
	rc := capi.Sqlite3Step(ptr)
	if rc != capi.SQLITE_ROW && rc != capi.SQLITE_DONE {
		return false, s.db.withCallbackErr(s.lastError(rc))
	}
	if err := s.db.withCallbackErr(nil); err != nil {
		return false, err
	}
	return rc == capi.SQLITE_ROW, nil
}

// Scan reads the current row after a successful Step, using the same destination types as Rows.Scan.
// Do not mix manual stepping with an active Rows iterator.
func (s *Stmt) Scan(dest ...any) error {
	ptr, err := s.handle()
	if err != nil {
		return err
	}
	if !s.hasRow {
		return fmt.Errorf("sqlite3: Scan called without a valid row")
	}
	return scanColumns(ptr, dest)
}

// Reset resets the statement for reuse without clearing its bindings. It
// reports any error from the previous execution.
func (s *Stmt) Reset() error {
	ptr, err := s.handle()
	if err != nil {
		return err
	}
	s.hasRow = false
	if rc := capi.Sqlite3Reset(ptr); rc != capi.SQLITE_OK {
		return s.db.withCallbackErr(s.lastError(rc))
	}
	return s.db.withCallbackErr(nil)
}

// ClearBindings sets all bind parameters to NULL.
func (s *Stmt) ClearBindings() error {
	ptr, err := s.handle()
	if err != nil {
		return err
	}
	if rc := capi.Sqlite3ClearBindings(ptr); rc != capi.SQLITE_OK {
		return s.lastError(rc)
	}
	return nil
}

// Exec executes the prepared statement with the given arguments.
func (s *Stmt) Exec(args ...any) (*Result, error) {
	if err := s.withCallbackErr(s.bind(args)); err != nil {
		return nil, err
	}
	// A read-only query can yield rows indefinitely. Only step it once.
	// Writes with RETURNING must run to completion to detect late errors.
	readOnly := capi.Sqlite3StmtReadonly(s.ptr) != 0
	for {
		row, err := s.step(s.ptr)
		if err != nil {
			// Leave the statement idle even when only a callback failed. The
			// reset repeats the step error, so only new callback errors are added.
			capi.Sqlite3Reset(s.ptr)
			return nil, s.db.withCallbackErr(err)
		}
		if !row || readOnly {
			break
		}
	}
	if rc := capi.Sqlite3Reset(s.ptr); rc != capi.SQLITE_OK {
		return nil, s.db.withCallbackErr(s.db.lastError(rc))
	}
	if err := s.db.withCallbackErr(nil); err != nil {
		return nil, err
	}
	lastID := capi.Sqlite3LastInsertRowid(s.db.ptr)
	changes := capi.Sqlite3Changes(s.db.ptr)
	return &Result{lastID: lastID, changes: int64(changes)}, nil
}

// Query executes the prepared statement and returns rows.
func (s *Stmt) Query(args ...any) (*Rows, error) {
	if err := s.withCallbackErr(s.bind(args)); err != nil {
		return nil, err
	}
	return &Rows{
		stmt:      s,
		ownsStmt:  false,
		exhausted: false,
	}, nil
}

// withCallbackErr also handles bind failures on nil or disconnected statements.
func (s *Stmt) withCallbackErr(err error) error {
	if s == nil || s.db == nil {
		return err
	}
	return s.db.withCallbackErr(err)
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
		return s.db.withCallbackErr(s.db.lastError(rc))
	}
	return s.db.withCallbackErr(nil)
}

// bind binds arguments to the prepared statement. SQLite uses 1-based indices.
func (s *Stmt) bind(args []any) error {
	if _, err := s.handle(); err != nil {
		return err
	}
	if len(args) != s.NumInput() {
		return fmt.Errorf("sqlite3: expected %d arguments, got %d", s.NumInput(), len(args))
	}
	// Reset returns the previous step error, if any, but still resets the statement.
	s.hasRow = false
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
			rc = capi.Sqlite3BindText(s.ptr, idx, v, int32(len(v)), transientDestructor)
		case []byte:
			if len(v) == 0 {
				rc = capi.Sqlite3BindZeroblob(s.ptr, idx, 0)
			} else {
				if len(v) > math.MaxInt32 {
					return bufferTooBig()
				}
				rc = capi.Sqlite3BindBlob(s.ptr, idx, unsafe.Pointer(&v[0]), int32(len(v)), transientDestructor)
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
