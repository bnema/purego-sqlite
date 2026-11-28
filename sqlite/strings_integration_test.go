//go:build integration

package sqlite_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/sqlite"
	"github.com/stretchr/testify/require"
)

func TestGeneratedStringWrappers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "strings.db")
	db, err := sqlite.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY, name VARCHAR(20))")
	require.NoError(t, err)

	require.True(t, strings.HasSuffix(db.DBFilename("main"), "strings.db"), db.DBFilename("main"))
	require.Equal(t, "main", db.DBName(0))
	require.Zero(t, db.DBReadOnly("main"))
	require.Equal(t, sqlite.SQLITE_TXN_NONE, db.TxnState(""))
	require.Equal(t, sqlite.SQLITE_TXN_NONE, db.TxnState("main"))
	require.Equal(t, -1, db.TxnState("missing"))

	stmt, err := db.Prepare("SELECT id, name FROM t WHERE id = :id AND name = ?2")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stmt.Close()) })
	require.Equal(t, ":id", stmt.BindParameterName(1))
	require.Empty(t, stmt.BindParameterName(5))
	require.Equal(t, 1, stmt.BindParameterIndex(":id"))
	require.Zero(t, stmt.BindParameterIndex(":missing"))
	require.Equal(t, "id", stmt.ColumnName(0))
	require.Equal(t, "name", stmt.ColumnName(1))
	require.Equal(t, "VARCHAR(20)", stmt.ColumnDeclType(1))
	require.Equal(t, "SELECT id, name FROM t WHERE id = :id AND name = ?2", stmt.SQL())

	require.NoError(t, stmt.BindInt64(1, 7))
	require.NoError(t, stmt.BindDouble(2, 1.5))
	require.Equal(t, "SELECT id, name FROM t WHERE id = 7 AND name = 1.5", stmt.ExpandedSQL())

	complete, err := sqlite.Complete("SELECT 1;")
	require.NoError(t, err)
	require.True(t, complete)
	complete, err = sqlite.Complete("SELECT 'unterminated")
	require.NoError(t, err)
	require.False(t, complete)
	require.NotEmpty(t, sqlite.LibVersion())
	require.Equal(t, "database is locked", sqlite.ErrString(sqlite.SQLITE_BUSY))
}

func TestLoadExtensionErrmsg(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	err = db.EnableLoadExtensionAPI(true)
	if errors.Is(err, sqlite.ErrNotAvailable) {
		t.Skipf("extension loading unavailable: %v", err)
	}
	require.NoError(t, err)
	_, err = db.Exec("SELECT load_extension('x')")
	require.ErrorContains(t, err, "not authorized")
	err = db.LoadExtension(filepath.Join(t.TempDir(), "missing.so"), "")
	require.ErrorIs(t, err, sqlite.ErrError)
	require.Contains(t, err.Error(), "missing.so", "the sqlite3_load_extension message replaces the generic one")
	require.NotContains(t, err.Error(), "not authorized")
	require.NoError(t, db.EnableLoadExtensionAPI(false))
	err = db.LoadExtension("missing.so", "")
	require.ErrorIs(t, err, sqlite.ErrError)
	require.ErrorContains(t, err, "not authorized")
}

func TestOpenFlagsReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ro.db")
	rw, err := sqlite.Open(path)
	require.NoError(t, err)
	_, err = rw.Exec("CREATE TABLE t (n INTEGER); INSERT INTO t VALUES (1);")
	require.NoError(t, err)
	require.NoError(t, rw.Close())

	ro, err := sqlite.OpenFlags(path, sqlite.SQLITE_OPEN_READONLY, "")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, ro.Close()) })
	require.Equal(t, 1, ro.DBReadOnly("main"))
	_, err = ro.Exec("INSERT INTO t VALUES (2)")
	require.ErrorIs(t, err, sqlite.ErrReadonly)

	uri, err := sqlite.Open("file:" + path + "?mode=ro")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, uri.Close()) })
	require.Equal(t, 1, uri.DBReadOnly("main"))
	_, err = uri.Exec("INSERT INTO t VALUES (2)")
	require.ErrorIs(t, err, sqlite.ErrReadonly)

	_, err = sqlite.OpenFlags(filepath.Join(t.TempDir(), "absent.db"), sqlite.SQLITE_OPEN_READONLY, "")
	require.ErrorIs(t, err, sqlite.ErrCantopen)
}

func TestOpenFlagsUnknownVFS(t *testing.T) {
	_, err := sqlite.OpenFlags(":memory:", sqlite.SQLITE_OPEN_READWRITE|sqlite.SQLITE_OPEN_CREATE, "no-such-vfs")
	require.ErrorIs(t, err, sqlite.ErrError)
	require.Contains(t, err.Error(), "no such vfs")
}

func TestBoundTextWithNUL(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE t (value TEXT)")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO t VALUES (?)", "a\x00b")
	require.NoError(t, err)
	rows, err := db.Query("SELECT value FROM t")
	require.NoError(t, err)
	defer rows.Close()
	require.True(t, rows.Next())
	var got string
	require.NoError(t, rows.Scan(&got))
	require.Equal(t, "a\x00b", got)
}
