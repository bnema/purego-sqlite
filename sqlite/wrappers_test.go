package sqlite

import (
	"math"
	"strconv"
	"sync"
	"testing"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stub replaces a capi function variable for the duration of a test.
func stub[F any](t *testing.T, target *F, fn F) {
	t.Helper()
	saved := *target
	*target = fn
	t.Cleanup(func() { *target = saved })
}

func fakeConn() *Conn {
	var sentinel byte
	return &Conn{ptr: unsafe.Pointer(&sentinel)}
}

func TestWrapperNotAvailable(t *testing.T) {
	var nilTimeout func(unsafe.Pointer, int32) int32
	stub(t, &capi.Sqlite3BusyTimeout, nilTimeout)
	var nilChanges func(unsafe.Pointer) int32
	stub(t, &capi.Sqlite3Changes, nilChanges)

	db := fakeConn()
	err := db.BusyTimeout(100)
	require.ErrorIs(t, err, ErrNotAvailable)
	assert.EqualError(t, err, "sqlite: function not available in the loaded library: sqlite3_busy_timeout")
	assert.PanicsWithError(t, "sqlite: function not available in the loaded library: sqlite3_changes", func() { db.Changes() })
}

func TestWrapperClosedReceiver(t *testing.T) {
	stub(t, &capi.Sqlite3Changes, func(unsafe.Pointer) int32 { panic("called with a closed handle") })
	stub(t, &capi.Sqlite3BusyTimeout, func(unsafe.Pointer, int32) int32 { panic("called with a closed handle") })
	stub(t, &capi.Sqlite3ColumnCount, func(unsafe.Pointer) int32 { panic("called with a closed handle") })

	for _, db := range []*Conn{nil, {}} {
		assert.Zero(t, db.Changes())
		assert.ErrorIs(t, db.BusyTimeout(1), ErrMisuse)
	}
	for _, s := range []*Stmt{nil, {}, {ptr: fakeConn().ptr, db: &Conn{}}} {
		assert.Zero(t, s.ColumnCount())
		assert.ErrorIs(t, s.BindNull(1), ErrMisuse)
	}
}

func TestWrapperConversions(t *testing.T) {
	var gotMS int32
	stub(t, &capi.Sqlite3BusyTimeout, func(_ unsafe.Pointer, ms int32) int32 { gotMS = ms; return SQLITE_OK })
	var gotCol int32
	stub(t, &capi.Sqlite3ColumnName, func(_ unsafe.Pointer, col int32) string { gotCol = col; return "name" })
	stub(t, &capi.Sqlite3GetAutocommit, func(unsafe.Pointer) int32 { return 1 })

	db := fakeConn()
	require.NoError(t, db.BusyTimeout(250))
	assert.EqualValues(t, 250, gotMS)
	if strconv.IntSize > 32 {
		big := int64(math.MaxInt32) + 1
		err := db.BusyTimeout(int(big))
		require.ErrorIs(t, err, ErrRange)
		assert.EqualError(t, err, "sqlite3: argument ms out of range (25)")
	}
	assert.True(t, db.Autocommit())

	s := &Stmt{db: db, ptr: db.ptr}
	col := int64(math.MaxInt32)
	if strconv.IntSize > 32 {
		col = math.MaxInt64
	}
	assert.Equal(t, "name", s.ColumnName(int(col)))
	assert.EqualValues(t, math.MaxInt32, gotCol, "out-of-range value arguments saturate")
}

func TestCStringHelpers(t *testing.T) {
	assert.Nil(t, nullableCString(""))
	p := nullableCString("main")
	require.NotNil(t, p)
	assert.Equal(t, []byte("main\x00"), unsafe.Slice(p, 5))
	assert.Equal(t, "main", goString(p))
	assert.Empty(t, goString(nil))
	assert.Equal(t, "main", goStringAddr(uintptr(unsafe.Pointer(p))))
	assert.Empty(t, goStringAddr(0))

	var freed unsafe.Pointer
	stub(t, &capi.Sqlite3Free, func(p unsafe.Pointer) { freed = p })
	msg := nullableCString("no such file")
	assert.Empty(t, ownedString(nil))
	assert.Nil(t, freed, "a NULL owned string is not freed")

	err := withErrmsg(&Error{Code: SQLITE_ERROR, Msg: "generic"}, msg)
	assert.EqualError(t, err, "sqlite3: no such file (1)")
	assert.Equal(t, unsafe.Pointer(msg), freed)
	freed = nil
	assert.NoError(t, withErrmsg(nil, nullableCString("warning")))
	assert.NotNil(t, freed, "messages are freed on success too")
}

func TestNullableStringWrapper(t *testing.T) {
	var got []*byte
	stub(t, &capi.Sqlite3TxnState, func(_ unsafe.Pointer, schema *byte) int32 {
		got = append(got, schema)
		return SQLITE_TXN_READ
	})
	db := fakeConn()
	assert.Equal(t, SQLITE_TXN_READ, db.TxnState(""))
	assert.Equal(t, SQLITE_TXN_READ, db.TxnState("temp"))
	require.Len(t, got, 2)
	assert.Nil(t, got[0], "an empty schema passes NULL")
	assert.Equal(t, "temp", goString(got[1]))
}

func TestWALCheckpointKeepsBusyCounts(t *testing.T) {
	stub(t, &capi.Sqlite3WALCheckpointV2, func(_ unsafe.Pointer, _ string, _ int32, log, checkpointed *int32) int32 {
		*log, *checkpointed = 7, 3
		return SQLITE_BUSY
	})
	stub(t, &capi.Sqlite3Errstr, func(int32) string { return "database is locked" })
	db := fakeConn()
	log, checkpointed, err := db.WALCheckpoint("main", SQLITE_CHECKPOINT_FULL)
	require.ErrorIs(t, err, ErrBusy)
	require.Equal(t, 7, log)
	require.Equal(t, 3, checkpointed)
	log, checkpointed, err = db.WALCheckpoint("", SQLITE_CHECKPOINT_FULL)
	require.ErrorIs(t, err, ErrBusy)
	require.Equal(t, -1, log)
	require.Equal(t, -1, checkpointed)
}

func TestInvalidSelectorsDoNotCallSQLite(t *testing.T) {
	db := fakeConn()
	stmt := &Stmt{db: db, ptr: db.ptr}
	stub(t, &capi.Sqlite3StmtStatus, func(unsafe.Pointer, int32, int32) int32 { t.Fatal("called stmt_status"); return 0 })
	stub(t, &capi.Sqlite3WALCheckpointV2, func(unsafe.Pointer, string, int32, *int32, *int32) int32 { t.Fatal("called checkpoint"); return 0 })
	_, err := stmt.Status(98, true)
	require.ErrorIs(t, err, ErrRange)
	_, _, err = db.WALCheckpoint("main", 100)
	require.ErrorIs(t, err, ErrRange)
	_, _, err = db.WALCheckpoint("main\x00other", SQLITE_CHECKPOINT_FULL)
	require.ErrorIs(t, err, ErrMisuse)
}

func TestEmbeddedNULDoesNotCallSQLite(t *testing.T) {
	stub(t, &capi.Sqlite3Complete, func(string) int32 { t.Fatal("called complete"); return 0 })
	stub(t, &capi.Sqlite3Exec, func(unsafe.Pointer, string, uintptr, unsafe.Pointer, unsafe.Pointer) int32 {
		t.Fatal("called exec")
		return 0
	})
	_, err := Complete("SELECT 1;\x00")
	require.ErrorIs(t, err, ErrMisuse)
	_, err = fakeConn().Exec("SELECT 1;\x00")
	require.ErrorIs(t, err, ErrMisuse)
}

func TestBlobOpenRequiresClose(t *testing.T) {
	stub(t, &capi.Sqlite3BlobClose, nil)
	stub(t, &capi.Sqlite3BlobOpen, func(unsafe.Pointer, string, string, string, int64, int32, unsafe.Pointer) int32 {
		t.Fatal("called blob_open")
		return 0
	})
	_, err := fakeConn().BlobOpen("main", "t", "b", 1, false)
	require.ErrorIs(t, err, ErrNotAvailable)
	require.ErrorContains(t, err, "sqlite3_blob_close")
}

func TestStmtStatusRuntimeVersionBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name  string
		op    int
		since int32
	}{
		{"VM_STEP", SQLITE_STMTSTATUS_VM_STEP, 3008000},
		{"REPREPARE", SQLITE_STMTSTATUS_REPREPARE, 3020000},
		{"RUN", SQLITE_STMTSTATUS_RUN, 3020000},
		{"MEMUSED", SQLITE_STMTSTATUS_MEMUSED, 3020000},
		{"FILTER_MISS", SQLITE_STMTSTATUS_FILTER_MISS, 3038000},
		{"FILTER_HIT", SQLITE_STMTSTATUS_FILTER_HIT, 3038000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, boundary := range []struct {
				name      string
				version   int32
				available bool
			}{
				{"below", tc.since - 1, false}, {"at", tc.since, true},
			} {
				t.Run(boundary.name, func(t *testing.T) {
					versionCalls, statusCalls := 0, 0
					stub(t, &capi.Sqlite3LibversionNumber, func() int32 { versionCalls++; return boundary.version })
					stub(t, &runtimeVersion, sync.OnceValue(readRuntimeVersion))
					db := fakeConn()
					stmt := &Stmt{db: db, ptr: db.ptr}
					stub(t, &capi.Sqlite3StmtStatus, func(ptr unsafe.Pointer, op, reset int32) int32 {
						statusCalls++
						require.Equal(t, stmt.ptr, ptr)
						require.EqualValues(t, tc.op, op)
						require.EqualValues(t, 1, reset)
						return 42
					})
					for range 2 {
						got, err := stmt.Status(tc.op, true)
						if boundary.available {
							require.NoError(t, err)
							require.Equal(t, 42, got)
						} else {
							require.ErrorIs(t, err, ErrNotAvailable)
						}
					}
					require.Equal(t, 1, versionCalls)
					if boundary.available {
						require.Equal(t, 2, statusCalls)
					} else {
						require.Zero(t, statusCalls)
					}
				})
			}
		})
	}
}

func TestBindTextPassesByteLengthAndTransient(t *testing.T) {
	db := fakeConn()
	stmt := &Stmt{db: db, ptr: db.ptr}
	calls := 0
	stub(t, &capi.Sqlite3BindText, func(ptr unsafe.Pointer, index int32, text string, n int32, dtor uintptr) int32 {
		calls++
		require.Equal(t, stmt.ptr, ptr)
		require.EqualValues(t, 2, index)
		require.Equal(t, "a\x00é", text)
		require.EqualValues(t, 4, n)
		require.Equal(t, transientDestructor, dtor)
		return SQLITE_OK
	})
	require.NoError(t, stmt.BindText(2, "a\x00é"))
	require.Equal(t, 1, calls)
}
