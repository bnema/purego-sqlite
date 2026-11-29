package sqlite

import (
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

const (
	busyHook hookKind = iota
	commitHook
	rollbackHook
	updateHook
	progressHook
	authorizerHook
)

type hookEntry[F any] struct {
	owner *Conn
	fn    F
}

func getHook[F any](id uintptr) (hookEntry[F], bool) {
	v, _ := hookRegistry.get(id)
	h, ok := v.(hookEntry[F])
	return h, ok
}

func setHook[F any](db *Conn, kind hookKind, name string, fn F, enabled bool, callback func() uintptr, install func(unsafe.Pointer, uintptr, uintptr) int32) error {
	ptr, err := db.handle()
	if err != nil {
		return err
	}
	if install == nil {
		return notAvailable(name)
	}
	var id, cb uintptr
	if enabled {
		cb = callback()
		id = hookRegistry.add(hookEntry[F]{db, fn})
	}
	if rc := install(ptr, cb, id); rc != capi.SQLITE_OK {
		hookRegistry.remove(id)
		return db.lastError(rc)
	}
	db.releaseHook(kind)
	if id != 0 {
		if db.ownedHooks == nil {
			db.ownedHooks = make(map[hookKind]uintptr)
		}
		db.ownedHooks[kind] = id
	}
	return nil
}

// BusyHandler installs a lock-contention handler; true retries and nil disables it.
// Do not use or modify this Conn from the callback (see sqlite3_busy_handler).
func (db *Conn) BusyHandler(fn func(count int) bool) error {
	return setHook(db, busyHook, "sqlite3_busy_handler", fn, fn != nil, busyCallback, capi.Sqlite3BusyHandler)
}

// BusyTimeout replaces the busy handler, including one set by BusyHandler,
// with SQLite's timed retry policy. A nonpositive timeout disables the handler.
func (db *Conn) BusyTimeout(ms int) error {
	ptr, err := db.handle()
	if err != nil {
		return err
	}
	if capi.Sqlite3BusyTimeout == nil {
		return notAvailable("sqlite3_busy_timeout")
	}
	n, ok := int32Arg(ms)
	if !ok {
		return argRangeError("ms")
	}
	if rc := capi.Sqlite3BusyTimeout(ptr, n); rc != capi.SQLITE_OK {
		return db.lastError(rc)
	}
	db.releaseHook(busyHook)
	return nil
}

func hookInstaller(fn func(unsafe.Pointer, uintptr, uintptr) uintptr) func(unsafe.Pointer, uintptr, uintptr) int32 {
	if fn == nil {
		return nil
	}
	return func(p unsafe.Pointer, cb, id uintptr) int32 { fn(p, cb, id); return capi.SQLITE_OK }
}

// CommitHook installs a commit callback; true vetoes the commit and nil disables it.
// Do not use or modify this Conn from the callback (see sqlite3_commit_hook).
func (db *Conn) CommitHook(fn func() bool) error {
	return setHook(db, commitHook, "sqlite3_commit_hook", fn, fn != nil, commitCallback, hookInstaller(capi.Sqlite3CommitHook))
}

// RollbackHook installs a rollback callback; nil disables it.
// Do not use or modify this Conn from the callback (see sqlite3_rollback_hook).
// It is not called for a rollback that a deferred Close performs after the
// last statement is finalized.
func (db *Conn) RollbackHook(fn func()) error {
	return setHook(db, rollbackHook, "sqlite3_rollback_hook", fn, fn != nil, rollbackCallback, hookInstaller(capi.Sqlite3RollbackHook))
}

// UpdateHook installs a row-change callback; nil disables it. The database and
// table names are copied. Do not use or modify this Conn from the callback
// (see sqlite3_update_hook).
func (db *Conn) UpdateHook(fn func(op int, db, table string, rowid int64)) error {
	return setHook(db, updateHook, "sqlite3_update_hook", fn, fn != nil, updateCallback, hookInstaller(capi.Sqlite3UpdateHook))
}

// ProgressHandler installs a callback approximately every n VM instructions.
// True interrupts; nil or n < 1 disables it. SQLite forbids using or modifying
// this Conn from the callback (see sqlite3_progress_handler).
func (db *Conn) ProgressHandler(n int, fn func() bool) error {
	var install func(unsafe.Pointer, uintptr, uintptr) int32
	if f := capi.Sqlite3ProgressHandler; f != nil {
		install = func(p unsafe.Pointer, cb, id uintptr) int32 { f(p, clampInt32(n), cb, id); return capi.SQLITE_OK }
	}
	return setHook(db, progressHook, "sqlite3_progress_handler", fn, fn != nil && n > 0, progressCallback, install)
}

// AuthResult is an SQLite authorization decision.
type AuthResult int

const (
	AuthOK     AuthResult = capi.SQLITE_OK
	AuthDeny   AuthResult = capi.SQLITE_DENY
	AuthIgnore AuthResult = capi.SQLITE_IGNORE
)

// SetAuthorizer installs an authorization callback; nil disables it. SQLite
// NULL arguments arrive as empty strings. Do not use or modify this Conn from
// the callback (see sqlite3_set_authorizer).
func (db *Conn) SetAuthorizer(fn func(action int, a1, a2, a3, a4 string) AuthResult) error {
	return setHook(db, authorizerHook, "sqlite3_set_authorizer", fn, fn != nil, authorizerCallback, capi.Sqlite3SetAuthorizer)
}

var busyCallback = newCallbackOnce[capi.Sqlite3BusyHandlerCallback1](callBusy)
var commitCallback = newCallbackOnce[capi.Sqlite3CommitHookCallback1](callCommit)
var rollbackCallback = newCallbackOnce[capi.Sqlite3RollbackHookCallback1](callRollback)
var updateCallback = newCallbackOnce[capi.Sqlite3UpdateHookCallback1](callUpdate)
var progressCallback = newCallbackOnce[capi.Sqlite3ProgressHandlerCallback1](callProgress)
var authorizerCallback = newCallbackOnce[capi.Sqlite3SetAuthorizerCallback1](callAuthorizer)

func callBusy(id uintptr, count int32) (rc int32) {
	if h, ok := getHook[func(int) bool](id); ok {
		defer capturePanic(h.owner, "busy handler")
		if h.fn(int(count)) {
			return 1
		}
	}
	return 0
}
func callCommit(id uintptr) int32   { return callVetoHook(id, "commit hook") }
func callProgress(id uintptr) int32 { return callVetoHook(id, "progress handler") }
func callVetoHook(id uintptr, where string) (rc int32) {
	h, ok := getHook[func() bool](id)
	if !ok {
		return 1
	}
	rc = 1
	defer capturePanic(h.owner, where)
	if !h.fn() {
		return 0
	}
	return 1
}
func callRollback(id uintptr) {
	if h, ok := getHook[func()](id); ok {
		defer capturePanic(h.owner, "rollback hook")
		h.fn()
	}
}
func callUpdate(id uintptr, op int32, db, table string, rowid int64) {
	if h, ok := getHook[func(int, string, string, int64)](id); ok {
		defer capturePanic(h.owner, "update hook")
		h.fn(int(op), db, table, rowid)
	}
}
func callAuthorizer(id uintptr, action int32, a1, a2, a3, a4 string) (rc int32) {
	rc = capi.SQLITE_DENY
	if h, ok := getHook[func(int, string, string, string, string) AuthResult](id); ok {
		defer capturePanic(h.owner, "authorizer")
		switch h.fn(int(action), a1, a2, a3, a4) {
		case AuthOK:
			return capi.SQLITE_OK
		case AuthIgnore:
			return capi.SQLITE_IGNORE
		}
	}
	return rc
}
