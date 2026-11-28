package sqlite

import (
	"math"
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
	err := db.BusyTimeout(math.MaxInt32 + 1)
	require.ErrorIs(t, err, ErrRange)
	assert.EqualError(t, err, "sqlite3: argument ms out of range (25)")
	assert.True(t, db.Autocommit())

	s := &Stmt{db: db, ptr: db.ptr}
	assert.Equal(t, "name", s.ColumnName(math.MaxInt64))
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
