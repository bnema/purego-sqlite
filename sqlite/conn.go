// Package sqlite provides direct access to SQLite through purego.
package sqlite

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
	"bnema.dev/purego-sqlite/internal/loader"
)

// Conn is an open SQLite database connection. A Conn must not be copied.
// A Conn is not safe for concurrent use except for Interrupt.
// Close all Rows and Stmt values before closing their Conn.
type Conn struct {
	noCopy          noCopy
	interruptMu     sync.Mutex     // protects the handle against Interrupt racing with Close
	ptr             unsafe.Pointer // sqlite3* handle
	callbackMu      sync.Mutex
	callbackErr     error
	ownedHooks      map[hookKind]uintptr
	ownedAggregates map[uintptr]struct{}
}

// The first Open call loads SQLite and registers its symbols.
var (
	initOnce sync.Once
	initErr  error
)

// The version symbol is stable for the lifetime of the loaded library.
// Missing version information fails closed for version-gated operations.
var runtimeVersion = sync.OnceValue(readRuntimeVersion)

func readRuntimeVersion() int {
	if capi.Sqlite3LibversionNumber == nil {
		return 0
	}
	return int(capi.Sqlite3LibversionNumber())
}

// loadLibrary loads SQLite and registers its symbols once, returning the cached
// result on later calls.
func loadLibrary() error {
	initOnce.Do(func() {
		handle, err := loader.Open()
		if err != nil {
			initErr = fmt.Errorf("sqlite: %w", err)
			return
		}
		capi.Register(handle)
		initErr = validateRequiredSymbols()
	})
	return initErr
}

// Open opens a SQLite database at the given path, or an in-memory database
// for ":memory:". It opens the database read-write, creating it if needed,
// and accepts SQLite "file:" URIs such as "file:app.db?mode=ro".
func Open(dsn string) (*Conn, error) {
	return OpenFlags(dsn, SQLITE_OPEN_READWRITE|SQLITE_OPEN_CREATE|SQLITE_OPEN_URI, "")
}

// OpenFlags opens a SQLite database with sqlite3_open_v2 flags such as
// SQLITE_OPEN_READONLY or SQLITE_OPEN_READWRITE|SQLITE_OPEN_CREATE. An empty
// vfs selects the default VFS.
func OpenFlags(dsn string, flags int, vfs string) (*Conn, error) {
	if err := checkCString("dsn", dsn); err != nil {
		return nil, err
	}
	if err := checkCString("vfs", vfs); err != nil {
		return nil, err
	}
	if err := loadLibrary(); err != nil {
		return nil, err
	}
	cFlags, ok := int32Arg(flags)
	if !ok {
		return nil, argRangeError("flags")
	}
	db := &Conn{}
	zVfs := nullableCString(vfs)
	rc := capi.Sqlite3OpenV2(dsn, unsafe.Pointer(&db.ptr), cFlags, zVfs)
	runtime.KeepAlive(zVfs)
	if rc != capi.SQLITE_OK {
		// SQLite returns a handle for most failures; it carries the message
		// and must still be closed.
		err := newError(db.ptr, rc)
		if db.ptr != nil {
			capi.Sqlite3CloseV2(db.ptr)
		}
		return nil, err
	}
	return db, nil
}

// Prepare prepares a SQL statement for execution.
func (db *Conn) Prepare(sql string) (*Stmt, error) {
	ptr, err := db.handle()
	if err != nil {
		return nil, err
	}
	if err := checkCString("sql", sql); err != nil {
		return nil, err
	}
	if len(sql) > math.MaxInt32 {
		return nil, newError(nil, capi.SQLITE_TOOBIG)
	}
	var stmtPtr unsafe.Pointer
	rc := capi.Sqlite3PrepareV2(
		ptr,
		sql,
		int32(len(sql)),
		unsafe.Pointer(&stmtPtr),
		nil, // pzTail - we don't use multi-statement parsing
	)
	if rc != capi.SQLITE_OK {
		return nil, db.withCallbackErr(db.lastError(rc))
	}
	if err := db.withCallbackErr(nil); err != nil {
		if stmtPtr != nil {
			capi.Sqlite3Finalize(stmtPtr)
		}
		return nil, db.withCallbackErr(err)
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
	ptr, err := db.handle()
	if err != nil {
		return nil, err
	}
	if len(args) == 0 {
		if err := checkCString("sql", sql); err != nil {
			return nil, err
		}
		// Fast path: use sqlite3_exec for argument-free statements.
		rc := capi.Sqlite3Exec(ptr, sql, 0, 0, nil)
		if rc != capi.SQLITE_OK {
			return nil, db.withCallbackErr(db.lastError(rc))
		}
		if err := db.withCallbackErr(nil); err != nil {
			return nil, err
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
		// Finalize can repeat the SQLite error already in execErr; keep only a
		// callback panic it reports.
		var p *CallbackPanicError
		if errors.As(closeErr, &p) {
			execErr = errors.Join(execErr, p)
		}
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
	if err := db.withCallbackErr(stmt.bind(args)); err != nil {
		if closeErr := stmt.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		return nil, db.withCallbackErr(err)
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
	db.interruptMu.Lock()
	defer db.interruptMu.Unlock()
	if db.ptr != nil {
		capi.Sqlite3Interrupt(db.ptr)
	}
}

// Close closes the database connection. Callbacks must not call Close or
// Interrupt on this Conn during Close: both methods take the close mutex.
//
// A *CallbackPanicError from Close reports a callback that panicked during
// close; the connection is closed nonetheless. Close statements first: with
// open statements SQLite defers the close, and callbacks such as the rollback
// hook are released before that deferred close runs them.
func (db *Conn) Close() error {
	db.interruptMu.Lock()
	defer db.interruptMu.Unlock()
	if db.ptr == nil {
		return nil
	}
	rc := capi.Sqlite3CloseV2(db.ptr)
	if rc != capi.SQLITE_OK {
		return db.withCallbackErr(db.lastError(rc))
	}
	for kind := range db.ownedHooks {
		db.releaseHook(kind)
	}
	db.ptr = nil
	// Statements must be closed first. Drop any instances SQLite did not finalize.
	for id := range db.ownedAggregates {
		aggregateInstances.remove(id)
	}
	db.ownedAggregates = nil
	// Hooks such as the rollback hook can run during close.
	return db.withCallbackErr(nil)
}

// lastError creates an Error from the last SQLite error on this connection.
func (db *Conn) lastError(rc int32) error {
	return newError(db.ptr, rc)
}
