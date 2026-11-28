//go:build integration

package capi_test

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"bnema.dev/purego"
	"bnema.dev/purego-sqlite/internal/capi"
	"bnema.dev/purego-sqlite/internal/loader"
	"github.com/stretchr/testify/require"
)

func TestNativeBindingABI(t *testing.T) {
	handle, err := loader.Open()
	require.NoError(t, err)
	capi.Register(handle)
	require.NotNil(t, capi.Sqlite3ExpandedSQL)
	var db, stmt unsafe.Pointer
	require.EqualValues(t, capi.SQLITE_OK, capi.Sqlite3Open(":memory:", unsafe.Pointer(&db)))
	t.Cleanup(func() { require.EqualValues(t, capi.SQLITE_OK, capi.Sqlite3Close(db)) })
	callback := purego.NewCallback(capi.Sqlite3BusyHandlerCallback1(func(uintptr, int32) int32 { return 0 }))
	require.NotZero(t, callback)
	require.EqualValues(t, capi.SQLITE_OK, capi.Sqlite3BusyHandler(db, callback, 0))
	require.EqualValues(t, capi.SQLITE_OK, capi.Sqlite3BusyHandler(db, 0, 0))
	var seen uintptr
	var columns int32
	var onRow capi.Sqlite3ExecCallback1 = func(id uintptr, n int32, _, _ uintptr) int32 {
		seen, columns = id, n
		return 0
	}
	rowCallback := purego.NewCallback(onRow)
	require.EqualValues(t, capi.SQLITE_OK, capi.Sqlite3Exec(db, "SELECT 1", rowCallback, 42, nil))
	require.Equal(t, uintptr(42), seen)
	require.Equal(t, int32(1), columns)
	require.EqualValues(t, capi.SQLITE_OK, capi.Sqlite3Exec(db, "CREATE TABLE abi_probe (v)", 0, 0, nil))
	require.EqualValues(t, capi.SQLITE_OK, capi.Sqlite3PrepareV2(db, "SELECT ?1, ?2", -1, unsafe.Pointer(&stmt), nil))
	t.Cleanup(func() { require.EqualValues(t, capi.SQLITE_OK, capi.Sqlite3Finalize(stmt)) })
	const transient = ^uintptr(0)
	text := []byte{'a', 'b', 'i', 0}
	blob := []byte{1, 2, 3}
	// Include the trailing NUL in the Go string so purego can pass through
	// the backing buffer without copying. Exclude it from SQLite's nByte.
	bindText := func() int32 {
		return capi.Sqlite3BindText(stmt, 1, unsafe.String(&text[0], len(text)), int32(len(text)-1), transient)
	}
	require.EqualValues(t, capi.SQLITE_OK, bindText())
	require.EqualValues(t, capi.SQLITE_OK, capi.Sqlite3BindBlob(stmt, 2, unsafe.Pointer(&blob[0]), int32(len(blob)), transient))
	text[0], blob[0] = 'X', 99
	expanded := capi.Sqlite3ExpandedSQL(stmt)
	require.NotNil(t, expanded)
	defer capi.Sqlite3Free(unsafe.Pointer(expanded))
	var sql strings.Builder
	for i := 0; ; i++ {
		b := *(*byte)(unsafe.Add(unsafe.Pointer(expanded), i))
		if b == 0 {
			break
		}
		sql.WriteByte(b)
	}
	require.Equal(t, "SELECT 'abi', x'010203'", sql.String())
	require.EqualValues(t, capi.SQLITE_ROW, capi.Sqlite3Step(stmt))
	gotText := capi.Sqlite3ColumnText(stmt, 0)
	require.Equal(t, "abi", string(unsafe.Slice(gotText, capi.Sqlite3ColumnBytes(stmt, 0))))
	gotBlob := capi.Sqlite3ColumnBlob(stmt, 1)
	require.Equal(t, []byte{1, 2, 3}, unsafe.Slice((*byte)(gotBlob), capi.Sqlite3ColumnBytes(stmt, 1)))
	runtime.KeepAlive(text)
	runtime.KeepAlive(blob)
}
