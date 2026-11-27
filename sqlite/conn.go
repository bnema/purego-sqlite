// Package sqlite provides direct access to SQLite through purego.
package sqlite

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
	"bnema.dev/purego-sqlite/internal/loader"
)

// Conn is an open SQLite database connection. A Conn must not be copied.
// Close all Rows and Stmt values before closing their Conn.
type Conn struct {
	noCopy noCopy
	ptr    unsafe.Pointer // sqlite3* handle
}

// The first Open call loads SQLite and registers its symbols.
var (
	initOnce sync.Once
	initErr  error
)

// Open opens a SQLite database at the given path, or an in-memory database for ":memory:".
func Open(dsn string) (*Conn, error) {
	initOnce.Do(func() {
		handle, err := loader.Open()
		if err != nil {
			initErr = fmt.Errorf("sqlite: %w", err)
			return
		}
		capi.Register(handle)
		initErr = validateRequiredSymbols()
	})
	if initErr != nil {
		return nil, initErr
	}
	db := &Conn{}
	// Use sqlite3_open rather than sqlite3_open_v2 because purego maps Go
	// string "" to a non-NULL char* "\0", but sqlite3_open_v2 requires a
	// real NULL pointer for the zVfs parameter to select the default VFS.
	// sqlite3_open opens in read-write + create mode by default, which is
	// the behaviour we want.
	rc := capi.Sqlite3Open(dsn, unsafe.Pointer(&db.ptr))
	if rc != capi.SQLITE_OK {
		// If open partially succeeded, there might be a handle to extract
		// an error message from, but we close it anyway.
		if db.ptr != nil {
			msg := capi.Sqlite3Errmsg(db.ptr)
			capi.Sqlite3CloseV2(db.ptr)
			return nil, &Error{Code: int(rc), Msg: msg}
		}
		return nil, &Error{Code: int(rc), Msg: "failed to open database"}
	}
	return db, nil
}

// Prepare prepares a SQL statement for execution.
func (db *Conn) Prepare(sql string) (*Stmt, error) {
	if len(sql) > math.MaxInt32 {
		return nil, &Error{Code: capi.SQLITE_TOOBIG, Msg: "SQL string too long"}
	}
	var stmtPtr unsafe.Pointer
	rc := capi.Sqlite3PrepareV2(
		db.ptr,
		sql,
		int32(len(sql)),
		unsafe.Pointer(&stmtPtr),
		nil, // pzTail - we don't use multi-statement parsing
	)
	if rc != capi.SQLITE_OK {
		return nil, db.lastError(rc)
	}
	if stmtPtr == nil {
		return nil, errors.New("sqlite3: empty statement")
	}
	nParams := capi.Sqlite3BindParameterCount(stmtPtr)
	return &Stmt{
		db:       db,
		ptr:      stmtPtr,
		numInput: int(nParams),
	}, nil
}

// Exec executes a SQL statement that does not return rows.
func (db *Conn) Exec(sql string, args ...any) (*Result, error) {
	if len(args) == 0 {
		// Fast path: use sqlite3_exec for argument-free statements.
		rc := capi.Sqlite3Exec(db.ptr, sql, nil, nil, nil)
		if rc != capi.SQLITE_OK {
			return nil, db.lastError(rc)
		}
		lastID := capi.Sqlite3LastInsertRowid(db.ptr)
		changes := capi.Sqlite3Changes(db.ptr)
		return &Result{lastID: lastID, changes: int64(changes)}, nil
	}

	stmt, err := db.Prepare(sql)
	if err != nil {
		return nil, err
	}
	result, execErr := stmt.Exec(args...)
	closeErr := stmt.Close()
	if execErr != nil {
		// Finalize can repeat the error already returned by sqlite3_step.
		return nil, execErr
	}
	return result, closeErr
}

// Query executes a SQL statement that returns rows.
func (db *Conn) Query(sql string, args ...any) (*Rows, error) {
	stmt, err := db.Prepare(sql)
	if err != nil {
		return nil, err
	}
	if err := stmt.bind(args); err != nil {
		if closeErr := stmt.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		return nil, err
	}
	return &Rows{
		stmt:      stmt,
		ownsStmt:  true,
		exhausted: false,
	}, nil
}

// Interrupt interrupts the currently executing SQLite operation. SQLite
// permits this call from a different goroutine than the interrupted operation.
func (db *Conn) Interrupt() {
	if db.ptr != nil {
		capi.Sqlite3Interrupt(db.ptr)
	}
}

// Close closes the database connection.
func (db *Conn) Close() error {
	if db.ptr == nil {
		return nil
	}
	rc := capi.Sqlite3CloseV2(db.ptr)
	if rc != capi.SQLITE_OK {
		return db.lastError(rc)
	}
	db.ptr = nil
	return nil
}

// lastError creates an Error from the last SQLite error on this connection.
func (db *Conn) lastError(rc int32) error {
	msg := capi.Sqlite3Errmsg(db.ptr)
	return &Error{Code: int(rc), Msg: msg}
}
