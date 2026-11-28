package sqlite

import (
	"errors"
	"fmt"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

// Rows is a result set from a SQLite query. A Rows value must not be copied.
// Close it before closing its Stmt or Conn.
type Rows struct {
	noCopy    noCopy
	stmt      *Stmt
	ownsStmt  bool // true when rows owns the stmt lifecycle (from db.Query)
	exhausted bool
	hasRow    bool // true after a successful Step returning SQLITE_ROW
	lastErr   error
}

var errRowsClosed = errors.New("sqlite3: rows are closed")

// Next advances to the next row. Returns false when exhausted or on error.
func (r *Rows) Next() bool {
	if r.stmt == nil || r.exhausted {
		return false
	}
	if r.stmt.ptr == nil || r.stmt.db.ptr == nil {
		r.lastErr = errStmtClosed()
		r.exhausted = true
		r.hasRow = false
		return false
	}
	r.stmt.hasRow = false
	rc := capi.Sqlite3Step(r.stmt.ptr)
	switch rc {
	case capi.SQLITE_ROW:
		r.hasRow = true
		return true
	case capi.SQLITE_DONE:
		r.exhausted = true
		r.hasRow = false
		return false
	default:
		r.lastErr = r.stmt.db.lastError(rc)
		r.exhausted = true
		r.hasRow = false
		return false
	}
}

// Scan reads the current row's columns into dest pointers.
// Supported dest types: *int, *int64, *float64, *string, *[]byte, *bool, *any.
func (r *Rows) Scan(dest ...any) error {
	if r.stmt == nil {
		return errRowsClosed
	}

	if r.stmt.ptr == nil || r.stmt.db.ptr == nil {
		return errStmtClosed()
	}
	if r.lastErr != nil {
		return r.lastErr
	}
	if !r.hasRow {
		return fmt.Errorf("sqlite3: Scan called without a valid row")
	}

	return scanColumns(r.stmt.ptr, dest)
}

func scanColumns(stmtPtr unsafe.Pointer, dest []any) error {
	ncols := int(capi.Sqlite3ColumnCount(stmtPtr))
	if len(dest) > ncols {
		return fmt.Errorf("sqlite3: Scan expected at most %d dest arguments, got %d", ncols, len(dest))
	}

	for i, d := range dest {
		col := int32(i)
		colType := capi.Sqlite3ColumnType(stmtPtr, col)

		switch dp := d.(type) {
		case *int:
			*dp = int(capi.Sqlite3ColumnInt64(stmtPtr, col))
		case *int64:
			*dp = capi.Sqlite3ColumnInt64(stmtPtr, col)
		case *float64:
			*dp = capi.Sqlite3ColumnDouble(stmtPtr, col)
		case *string:
			*dp = columnText(stmtPtr, col)
		case *[]byte:
			if colType == capi.SQLITE_NULL {
				*dp = nil
			} else {
				blobPtr := capi.Sqlite3ColumnBlob(stmtPtr, col)
				nbytes := capi.Sqlite3ColumnBytes(stmtPtr, col)
				if nbytes == 0 || blobPtr == nil {
					*dp = nil
				} else {
					buf := make([]byte, nbytes)
					copy(buf, unsafe.Slice((*byte)(blobPtr), nbytes))
					*dp = buf
				}
			}
		case *bool:
			*dp = capi.Sqlite3ColumnInt64(stmtPtr, col) != 0
		case *any:
			switch colType {
			case capi.SQLITE_INTEGER:
				*dp = capi.Sqlite3ColumnInt64(stmtPtr, col)
			case capi.SQLITE_FLOAT:
				*dp = capi.Sqlite3ColumnDouble(stmtPtr, col)
			case capi.SQLITE3_TEXT:
				*dp = columnText(stmtPtr, col)
			case capi.SQLITE_BLOB:
				blobPtr := capi.Sqlite3ColumnBlob(stmtPtr, col)
				nbytes := capi.Sqlite3ColumnBytes(stmtPtr, col)
				if nbytes == 0 || blobPtr == nil {
					*dp = []byte(nil)
				} else {
					buf := make([]byte, nbytes)
					copy(buf, unsafe.Slice((*byte)(blobPtr), nbytes))
					*dp = buf
				}
			case capi.SQLITE_NULL:
				*dp = nil
			}
		default:
			return fmt.Errorf("sqlite3: unsupported Scan dest type %T at index %d", d, i)
		}
	}
	return nil
}

// Err returns the error, if any, that was encountered during iteration.
func (r *Rows) Err() error {
	return r.lastErr
}

// Columns returns the column names for the result set.
func (r *Rows) Columns() ([]string, error) {
	if r.stmt == nil {
		return nil, errRowsClosed
	}

	if r.stmt.ptr == nil || r.stmt.db.ptr == nil {
		return nil, errStmtClosed()
	}
	stmtPtr := r.stmt.ptr
	ncols := int(capi.Sqlite3ColumnCount(stmtPtr))
	names := make([]string, ncols)
	for i := 0; i < ncols; i++ {
		names[i] = capi.Sqlite3ColumnName(stmtPtr, int32(i))
	}
	return names, nil
}

// ColumnDeclTypes returns the declared types for result-set columns. SQLite
// returns an empty string for expressions and columns without a declared type.
func (r *Rows) ColumnDeclTypes() ([]string, error) {
	if r.stmt == nil {
		return nil, errRowsClosed
	}

	if r.stmt.ptr == nil || r.stmt.db.ptr == nil {
		return nil, errStmtClosed()
	}
	stmtPtr := r.stmt.ptr
	ncols := int(capi.Sqlite3ColumnCount(stmtPtr))
	types := make([]string, ncols)
	for i := 0; i < ncols; i++ {
		types[i] = capi.Sqlite3ColumnDecltype(stmtPtr, int32(i))
	}
	return types, nil
}

// Close resets the statement (and finalizes it if rows owns it).
func (r *Rows) Close() error {
	r.exhausted = true
	r.hasRow = false
	s := r.stmt
	r.stmt = nil
	if s == nil || s.ptr == nil {
		return nil
	}
	if r.ownsStmt {
		return s.Close()
	}
	if s.db.ptr == nil {
		return errStmtClosed()
	}
	s.hasRow = false
	if rc := capi.Sqlite3Reset(s.ptr); rc != capi.SQLITE_OK && r.lastErr == nil {
		return s.db.lastError(rc)
	}
	return nil
}

// columnText extracts a string from Sqlite3ColumnText (*byte) return.
func columnText(stmtPtr unsafe.Pointer, col int32) string {
	textPtr := capi.Sqlite3ColumnText(stmtPtr, col)
	if textPtr == nil {
		return ""
	}
	nbytes := capi.Sqlite3ColumnBytes(stmtPtr, col)
	if nbytes == 0 {
		return ""
	}
	return string(unsafe.Slice(textPtr, nbytes))
}

// Result describes the outcome of a SQLite exec operation.
type Result struct {
	lastID  int64
	changes int64
}

// LastInsertId returns the last inserted row ID.
func (r *Result) LastInsertId() (int64, error) {
	return r.lastID, nil
}

// RowsAffected returns the number of rows affected by the statement.
func (r *Result) RowsAffected() (int64, error) {
	return r.changes, nil
}
