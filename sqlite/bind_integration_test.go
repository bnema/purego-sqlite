//go:build integration

package sqlite

import (
	"testing"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/require"
)

// The hand-written Exec and Query rebind their arguments, so this test steps
// the statement directly to observe values bound by the generated methods.
func TestGeneratedBindBlobEmptyAndNil(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	stmt, err := db.Prepare("SELECT typeof(?1), length(?1), typeof(?2), typeof(?3), ?3, typeof(?4)")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stmt.Close()) })
	require.Same(t, db, stmt.Conn())

	require.NoError(t, stmt.BindBlob(1, []byte{}))
	require.NoError(t, stmt.BindBlob64(2, nil))
	payload := []byte("xyz")
	require.NoError(t, stmt.BindBlob(3, payload))
	payload[0] = 'X' // SQLITE_TRANSIENT copied the bytes during the call
	require.NoError(t, stmt.BindBlob64(4, []byte{}))

	row, err := stmt.Step()
	require.NoError(t, err)
	require.True(t, row)
	require.Equal(t, "blob", columnText(stmt.ptr, 0), "an empty non-nil slice binds an empty blob")
	require.Zero(t, capi.Sqlite3ColumnInt(stmt.ptr, 1))
	require.Equal(t, "null", columnText(stmt.ptr, 2), "a nil slice binds NULL")
	require.Equal(t, "blob", columnText(stmt.ptr, 3))
	require.Equal(t, SQLITE_BLOB, int(capi.Sqlite3ColumnType(stmt.ptr, 4)))
	require.Equal(t, 3, int(capi.Sqlite3ColumnBytes(stmt.ptr, 4)))
	require.Equal(t, "xyz", columnText(stmt.ptr, 4))
	require.Equal(t, "blob", columnText(stmt.ptr, 5))
}

func TestBindTextRoundTrip(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	stmt, err := db.Prepare("SELECT ?")
	require.NoError(t, err)
	defer stmt.Close()
	for _, want := range []string{"a\x00b", ""} {
		require.NoError(t, stmt.BindText(1, want))
		row, err := stmt.Step()
		require.NoError(t, err)
		require.True(t, row)
		var got any
		require.NoError(t, stmt.Scan(&got))
		require.Equal(t, want, got)
		require.NoError(t, stmt.Reset())
	}
}
