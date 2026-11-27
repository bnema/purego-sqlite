//go:build integration

package sqliteiface_test

import (
	"testing"

	"bnema.dev/purego-sqlite/sqlite"
	"bnema.dev/purego-sqlite/sqlite/sqliteiface"
	"github.com/stretchr/testify/require"
)

func TestWrapReturnsNilInterfacesOnError(t *testing.T) {
	conn, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	db := sqliteiface.Wrap(conn)

	stmt, err := db.Prepare("invalid SQL")
	require.Error(t, err)
	require.True(t, stmt == nil, "Prepare must return a nil interface")
	result, err := db.Exec("invalid SQL")
	require.Error(t, err)
	require.True(t, result == nil, "Conn.Exec must return a nil interface")
	rows, err := db.Query("invalid SQL")
	require.Error(t, err)
	require.True(t, rows == nil, "Conn.Query must return a nil interface")

	stmt, err = db.Prepare("SELECT 1")
	require.NoError(t, err)
	require.NoError(t, stmt.Close())
	result, err = stmt.Exec()
	require.Error(t, err)
	require.True(t, result == nil, "Stmt.Exec must return a nil interface")
	rows, err = stmt.Query()
	require.Error(t, err)
	require.True(t, rows == nil, "Stmt.Query must return a nil interface")
}
