//go:build integration

package sqlite_test

import (
	"testing"

	"bnema.dev/purego-sqlite/sqlite"
	"github.com/stretchr/testify/require"
)

func TestGeneratedConnWrappers(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	require.NoError(t, db.BusyTimeout(100))
	require.True(t, db.Autocommit())
	_, err = db.Exec("CREATE TABLE t (n INTEGER)")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO t VALUES (1), (2), (3)")
	require.NoError(t, err)
	require.Equal(t, 3, db.Changes())
	require.EqualValues(t, 3, db.Changes64())
	require.EqualValues(t, 3, db.LastInsertRowID())
	_, err = db.Exec("UPDATE t SET n = n + 1 WHERE n > 1")
	require.NoError(t, err)
	require.Equal(t, 2, db.Changes())
	require.Equal(t, 5, db.TotalChanges())

	_, err = db.Exec("BEGIN")
	require.NoError(t, err)
	require.False(t, db.Autocommit())
	_, err = db.Exec("ROLLBACK")
	require.NoError(t, err)
	require.True(t, db.Autocommit())

	require.Positive(t, sqlite.LibVersionNumber())
	require.Positive(t, sqlite.KeywordCount())
}

func TestGeneratedStmtWrappers(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec("CREATE TABLE t (a INTEGER, b TEXT)")
	require.NoError(t, err)

	sel, err := db.Prepare("SELECT a, b, a + 1 FROM t WHERE a > ?")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sel.Close()) })
	require.Equal(t, 3, sel.ColumnCount())
	require.Equal(t, 1, sel.BindParameterCount())
	require.True(t, sel.ReadOnly())
	require.False(t, sel.Busy())

	ins, err := db.Prepare("INSERT INTO t VALUES (?, ?)")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, ins.Close()) })
	require.Zero(t, ins.ColumnCount())
	require.Equal(t, 2, ins.BindParameterCount())
	require.False(t, ins.ReadOnly())
	require.NoError(t, ins.BindInt64(1, 42))
	require.NoError(t, ins.BindNull(2))
	require.ErrorIs(t, ins.BindInt(3, 1), sqlite.ErrRange)

	require.NoError(t, sel.Close())
	require.Zero(t, sel.ColumnCount(), "closed statements report zero values")
	require.ErrorIs(t, sel.BindNull(1), sqlite.ErrMisuse)
}

func TestExtendedResultCodesBool(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec("CREATE TABLE t (id INTEGER UNIQUE); INSERT INTO t VALUES (1)")
	require.NoError(t, err)
	for _, on := range []bool{true, false} {
		require.NoError(t, db.ExtendedResultCodes(on))
		_, err = db.Exec("INSERT INTO t VALUES (1)")
		require.ErrorIs(t, err, sqlite.ErrConstraintUnique)
		want := sqlite.SQLITE_CONSTRAINT
		if on {
			want = sqlite.SQLITE_CONSTRAINT_UNIQUE
		}
		require.Equal(t, want, db.ErrCode())
	}
}
