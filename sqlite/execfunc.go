package sqlite

import (
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

type execCallbackEntry struct {
	owner *Conn
	fn    func([]string, []*string) bool
}

var execCallbacks registry[execCallbackEntry]
var execCallback = newCallbackOnce[capi.Sqlite3ExecCallback1](callExec)

// ExecFunc executes semicolon-separated SQL statements and calls fn for each
// result row. Values are SQLite's NUL-terminated text representations, so text
// and BLOBs stop at their first NUL byte; use Query to read them in full. A nil
// value denotes SQL NULL. Columns and values are copied and may be retained.
// Returning true aborts execution with ErrAbort. A nil fn discards rows.
//
// SQLite permits nested queries on this Conn, but the callback must not close
// it while ExecFunc is running (see sqlite3_exec). Do not use it concurrently.
func (db *Conn) ExecFunc(sql string, fn func(columns []string, values []*string) bool) error {
	ptr, err := db.handle()
	if err != nil {
		return err
	}
	if err := checkCString("sql", sql); err != nil {
		return err
	}
	var cb, id uintptr
	if fn != nil {
		cb = execCallback()
		id = execCallbacks.add(execCallbackEntry{db, fn})
		defer execCallbacks.remove(id)
	}
	var msg *byte
	rc := capi.Sqlite3Exec(ptr, sql, cb, id, unsafe.Pointer(&msg))
	if rc != capi.SQLITE_OK {
		err = db.lastError(rc)
	}
	return db.withCallbackErr(withErrmsg(err, msg))
}

func callExec(id uintptr, argc int32, values, columns uintptr) (rc int32) {
	rc = 1
	entry, ok := execCallbacks.get(id)
	if !ok {
		return rc
	}
	// Legacy PRAGMA empty_result_callbacks can supply column names without a row.
	if values == 0 {
		return 0
	}
	defer capturePanic(entry.owner, "exec callback")
	names := make([]string, argc)
	row := make([]*string, argc)
	for i, p := range execStringPointers(columns, argc) {
		names[i] = goString(p)
	}
	for i, p := range execStringPointers(values, argc) {
		if p != nil {
			text := goString(p)
			row[i] = &text
		}
	}
	if !entry.fn(names, row) {
		return 0
	}
	return rc
}

func execStringPointers(addr uintptr, n int32) []*byte {
	// The ABI transports char** as a word. Load its pointer representation
	// from that word (not an integer-to-pointer conversion); SQLite owns the
	// array and guarantees n elements until the callback returns.
	return unsafe.Slice(*(***byte)(unsafe.Pointer(&addr)), n)
}
