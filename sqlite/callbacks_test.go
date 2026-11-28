package sqlite

import (
	"errors"
	"sync"
	"testing"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/require"
)

func TestCallbackRegistry(t *testing.T) {
	var r registry[int]
	for i := 1; i <= 5000; i++ {
		id := r.add(i)
		require.Equal(t, uintptr(i), id)
		v, ok := r.get(id)
		require.True(t, ok)
		require.Equal(t, i, v)
		r.remove(id)
		_, ok = r.get(id)
		require.False(t, ok)
	}
	require.Zero(t, r.len())
	r.last = uint64(^uintptr(0)) - 1
	require.Equal(t, ^uintptr(0), r.add(0))
	require.Panics(t, func() { r.add(1) })
	require.Equal(t, 1, r.len())
}

func TestCallbackRegistryConcurrent(t *testing.T) {
	var r registry[int]
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			for range 300 {
				id := r.add(i)
				if v, ok := r.get(id); !ok || v != i {
					t.Errorf("get(%d) = %d, %t; want %d, true", id, v, ok, i)
				}
				r.remove(id)
			}
		})
	}
	wg.Wait()
	require.Zero(t, r.len())
	require.Equal(t, uintptr(4801), r.add(0))
}

func TestReleaseOwnedHook(t *testing.T) {
	const kind hookKind = 1
	id := hookRegistry.add("one")
	otherID := hookRegistry.add("two")
	t.Cleanup(func() { hookRegistry.remove(id); hookRegistry.remove(otherID) })
	db := &Conn{ownedHooks: map[hookKind]uintptr{kind: id}}
	db.releaseHook(kind)
	db.releaseHook(kind)
	require.Empty(t, db.ownedHooks)
	_, ok := hookRegistry.get(id)
	require.False(t, ok)
	_, ok = hookRegistry.get(otherID)
	require.True(t, ok)
}

func panicInCallback(db *Conn, where string, value any) {
	defer capturePanic(db, where)
	panic(value)
}

func TestCaptureCallbackPanic(t *testing.T) {
	var db Conn
	func() { defer capturePanic(&db, "normal") }()
	require.NoError(t, db.takeCallbackErr())
	cause := errors.New("first")
	panicInCallback(&db, "first callback", cause)
	panicInCallback(&db, "second callback", "second")
	err := db.takeCallbackErr()
	var captured *CallbackPanicError
	require.ErrorAs(t, err, &captured)
	require.ErrorIs(t, err, cause)
	require.Equal(t, cause, captured.Value)
	require.Equal(t, "first callback", captured.Where)
	require.NoError(t, db.takeCallbackErr())
	panicInCallback(&db, "new callback", "not an error")
	err = db.takeCallbackErr()
	require.ErrorContains(t, err, "not an error")
	require.Nil(t, errors.Unwrap(err))
}

func TestCallbackPanicExecutionPaths(t *testing.T) {
	cause := errors.New("callback cause")
	for _, path := range []string{"step", "stmt exec", "stmt query", "conn query", "conn exec", "bound conn exec", "prepare"} {
		for _, nativeError := range []bool{false, true} {
			name := path + "/success"
			if nativeError {
				name = path + "/native error"
			}
			t.Run(name, func(t *testing.T) {
				db := fakeConn()
				var token byte
				s := &Stmt{db: db, ptr: unsafe.Pointer(&token)}
				status := func(ok int32) int32 {
					panicInCallback(db, path, cause)
					if nativeError {
						return capi.SQLITE_AUTH
					}
					return ok
				}
				stub(t, &capi.Sqlite3Step, func(unsafe.Pointer) int32 { return status(capi.SQLITE_ROW) })
				stub(t, &capi.Sqlite3Exec, func(unsafe.Pointer, string, uintptr, uintptr, unsafe.Pointer) int32 { return status(capi.SQLITE_OK) })
				stub(t, &capi.Sqlite3ExtendedErrcode, func(unsafe.Pointer) int32 { return capi.SQLITE_AUTH })
				stub(t, &capi.Sqlite3Errmsg, func(unsafe.Pointer) string { return "authorization failed" })
				stub(t, &capi.Sqlite3Reset, func(unsafe.Pointer) int32 { return capi.SQLITE_OK })
				stub(t, &capi.Sqlite3ClearBindings, func(unsafe.Pointer) int32 { return capi.SQLITE_OK })
				stub(t, &capi.Sqlite3StmtReadonly, func(unsafe.Pointer) int32 { return 1 })
				stub(t, &capi.Sqlite3BindParameterCount, func(unsafe.Pointer) int32 { return int32(s.numInput) })
				stub(t, &capi.Sqlite3BindNull, func(unsafe.Pointer, int32) int32 { return capi.SQLITE_OK })
				finalized := false
				stub(t, &capi.Sqlite3Finalize, func(unsafe.Pointer) int32 { finalized = true; return capi.SQLITE_OK })
				stub(t, &capi.Sqlite3PrepareV2, func(_ unsafe.Pointer, _ string, _ int32, out, _ unsafe.Pointer) int32 {
					if path == "prepare" && nativeError {
						return status(capi.SQLITE_OK)
					}
					*(*unsafe.Pointer)(out) = s.ptr
					if path == "prepare" {
						return status(capi.SQLITE_OK)
					}
					return capi.SQLITE_OK
				})
				var err error
				switch path {
				case "step":
					var row bool
					row, err = s.Step()
					require.False(t, row)
					require.False(t, s.hasRow)
				case "stmt exec":
					_, err = s.Exec()
				case "stmt query", "conn query":
					var rows *Rows
					if path == "stmt query" {
						rows, err = s.Query()
					} else {
						rows, err = db.Query("SELECT 1")
					}
					require.NoError(t, err)
					require.False(t, rows.Next())
					err = rows.Err()
				case "conn exec":
					_, err = db.Exec("SELECT 1")
				case "bound conn exec":
					s.numInput = 1
					_, err = db.Exec("SELECT ?", nil)
					require.True(t, finalized)
				case "prepare":
					_, err = db.Query("SELECT 1")
					require.Equal(t, !nativeError, finalized)
				}
				var captured *CallbackPanicError
				require.ErrorAs(t, err, &captured)
				require.ErrorIs(t, err, cause)
				require.Equal(t, path, captured.Where)
				if nativeError {
					require.ErrorIs(t, err, ErrAuth)
				} else {
					require.Same(t, captured, err)
				}
				require.NoError(t, db.takeCallbackErr())
			})
		}
	}
}
