package sqlite

import (
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

const collationCallbackName = "collation"

type collation struct {
	owner *Conn
	cmp   func(string, string) int
}

var collations registry[collation]
var collationCallback = newCallbackOnce[capi.Sqlite3CreateCollationV2Callback1](compareCollation)
var collationDestroy = newCallbackOnce[capi.Sqlite3CreateCollationV2Callback2](collations.remove)

// CreateCollation registers a UTF-8 collation, or removes it if cmp is nil.
// The comparator must be safe for concurrent calls from SQLite sorter workers.
// The comparator must define a consistent ordering. Its arguments borrow SQLite memory: do not retain them beyond the call
// unless you copy them (for example with strings.Clone). Do not call back into
// this Conn from the comparator.
//
// The comparator must not panic. SQLite has no error path for comparisons: a
// recovered panic is reported as a *CallbackPanicError and interrupts the
// statement, but a short statement can still complete with the comparison
// treated as equal. If that happens during a write, indexes using the
// collation may be inconsistent; run REINDEX after fixing the comparator.
func (db *Conn) CreateCollation(name string, cmp func(a, b string) int) error {
	ptr, err := db.handle()
	if err != nil {
		return err
	}
	if err := checkCString("collation name", name); err != nil {
		return err
	}
	if capi.Sqlite3CreateCollationV2 == nil {
		return notAvailable("sqlite3_create_collation_v2")
	}
	var id, compare, destroy uintptr
	if cmp != nil {
		if capi.Sqlite3Interrupt == nil {
			return notAvailable("sqlite3_interrupt")
		}
		compare, destroy = collationCallback(), collationDestroy()
		id = collations.add(collation{owner: db, cmp: cmp})
	}
	if rc := capi.Sqlite3CreateCollationV2(ptr, name, capi.SQLITE_UTF8, id, compare, destroy); rc != capi.SQLITE_OK {
		// Unlike create_function_v2, SQLite does not call xDestroy on failure.
		collations.remove(id)
		return db.lastError(rc)
	}
	return nil
}

func compareCollation(id uintptr, n int32, a uintptr, m int32, b uintptr) (result int32) {
	entry, ok := collations.get(id)
	if !ok {
		return 0
	}
	completed := false
	defer func() {
		if !completed {
			// The active SQLite call pins the handle's lifetime until the comparator
			// returns. Interrupt is safe even on an auxiliary sorter thread.
			capi.Sqlite3Interrupt(entry.owner.ptr)
		}
	}()
	defer capturePanic(entry.owner, collationCallbackName)
	// The addresses originate from SQLite; the strings borrow its buffers.
	cmp := entry.cmp(unsafe.String(*(**byte)(unsafe.Pointer(&a)), n), unsafe.String(*(**byte)(unsafe.Pointer(&b)), m))
	completed = true
	if cmp < 0 {
		return -1
	}
	if cmp > 0 {
		return 1
	}
	return 0
}
