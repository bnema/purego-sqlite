//go:build integration

package sqlite_test

import (
	"testing"

	"bnema.dev/purego-sqlite/sqlite"
	"github.com/stretchr/testify/require"
)

func TestConnPreparedStatement(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	_, err = db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	require.NoError(t, err)
	insert, err := db.Prepare("INSERT INTO t (name) VALUES (?)")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, insert.Close()) })
	require.Equal(t, 1, insert.NumInput())
	result, err := insert.Exec("Alice")
	require.NoError(t, err)
	id, err := result.LastInsertId()
	require.NoError(t, err)
	require.EqualValues(t, 1, id)
	affected, err := result.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, 1, affected)

	rows, err := db.Query("SELECT name FROM t WHERE id = ?", id)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, rows.Close()) })
	types, err := rows.ColumnDeclTypes()
	require.NoError(t, err)
	require.Equal(t, []string{"TEXT"}, types)
	require.True(t, rows.Next())
	var name string
	require.NoError(t, rows.Scan(&name))
	require.Equal(t, "Alice", name)
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}
