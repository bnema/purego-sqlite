//go:build integration

package sqlite_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"bnema.dev/purego-sqlite/internal/capi"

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

func TestStrictBindArgumentCount(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	_, err = db.Exec("CREATE TABLE t (n INTEGER); INSERT INTO t VALUES (0);")
	require.NoError(t, err)
	stmt, err := db.Prepare("INSERT INTO t VALUES (?)")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stmt.Close()) })
	_, err = stmt.Exec(1)
	require.NoError(t, err)
	_, err = stmt.Exec()
	require.EqualError(t, err, "sqlite3: expected 1 arguments, got 0")
	_, err = stmt.Exec(2)
	require.NoError(t, err)
	_, err = stmt.Query()
	require.EqualError(t, err, "sqlite3: expected 1 arguments, got 0")
	_, err = db.Exec("INSERT INTO t VALUES (?)", 3, 4)
	require.EqualError(t, err, "sqlite3: expected 1 arguments, got 2")
	_, err = db.Query("SELECT ?")
	require.EqualError(t, err, "sqlite3: expected 1 arguments, got 0")

	rows, err := db.Query("SELECT n FROM t ORDER BY n")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, rows.Close()) })
	var values []int
	for rows.Next() {
		var n int
		require.NoError(t, rows.Scan(&n))
		values = append(values, n)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []int{0, 1, 2}, values)
}

func TestRowsAfterClose(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	rows, err := db.Query("SELECT 1")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, rows.Close()) })
	require.True(t, rows.Next())
	require.NoError(t, rows.Close())
	require.False(t, rows.Next())
	var n int
	require.EqualError(t, rows.Scan(&n), "sqlite3: rows are closed")
	_, err = rows.Columns()
	require.EqualError(t, err, "sqlite3: rows are closed")
	_, err = rows.ColumnDeclTypes()
	require.EqualError(t, err, "sqlite3: rows are closed")
}

func TestConnExecReportsStepErrorOnce(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec("CREATE TABLE t (n INTEGER UNIQUE); INSERT INTO t VALUES (1);")
	require.NoError(t, err)

	result, err := db.Exec("INSERT INTO t VALUES (?)", 1)
	require.Nil(t, result)
	var sqliteErr *sqlite.Error
	require.ErrorAs(t, err, &sqliteErr)
	require.Same(t, sqliteErr, err, "finalize must not repeat the step error")
}

func TestEmptyAndClosedStatements(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	for _, sql := range []string{"", " \t\n", "-- comment\n/* another comment */"} {
		_, err := db.Prepare(sql)
		require.EqualError(t, err, "sqlite3: empty statement")
		_, err = db.Query(sql)
		require.EqualError(t, err, "sqlite3: empty statement")
		_, err = db.Exec(sql, 1)
		require.EqualError(t, err, "sqlite3: empty statement")
		_, err = db.Exec(sql)
		require.NoError(t, err)
	}
	stmt, err := db.Prepare("SELECT ?")
	require.NoError(t, err)
	require.NoError(t, stmt.Close())
	_, err = stmt.Exec()
	require.ErrorIs(t, err, sqlite.ErrMisuse)
	require.EqualError(t, err, "sqlite3: statement is closed (21)")
	_, err = stmt.Query(1)
	require.ErrorIs(t, err, sqlite.ErrMisuse)
	require.EqualError(t, err, "sqlite3: statement is closed (21)")
}

func TestReturningUnderLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locked.db")
	a, err := sqlite.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, a.Close()) })
	if capi.Sqlite3LibversionNumber() < 3035000 {
		t.Skip("RETURNING requires SQLite 3.35.0 or later")
	}
	_, err = a.Exec("PRAGMA journal_mode=DELETE; CREATE TABLE t (n INTEGER); INSERT INTO t VALUES (0);")
	require.NoError(t, err)
	b, err := sqlite.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, b.Close()) })
	_, err = b.Exec("PRAGMA busy_timeout=0")
	require.NoError(t, err)
	stmt, err := b.Prepare("INSERT INTO t VALUES (1) RETURNING n")
	require.NoError(t, err)
	t.Cleanup(func() { _ = stmt.Close() })

	_, err = a.Exec("BEGIN IMMEDIATE")
	require.NoError(t, err)
	_, err = stmt.Exec()
	require.ErrorIs(t, err, sqlite.ErrBusy)
	_, err = a.Exec("ROLLBACK")
	require.NoError(t, err)

	// A reader in rollback-journal mode allows RETURNING to produce a row,
	// but prevents the writer from committing when the statement completes.
	reader, err := a.Query("SELECT n FROM t")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reader.Close()) })
	require.True(t, reader.Next())
	rows, err := stmt.Query()
	require.NoError(t, err)
	require.True(t, rows.Next())
	require.ErrorIs(t, rows.Close(), sqlite.ErrBusy)
	_, err = stmt.Exec()
	require.ErrorIs(t, err, sqlite.ErrBusy)
	require.NoError(t, reader.Close())
	_, err = stmt.Exec()
	require.NoError(t, err)
}

func TestStmtExecReadOnlyDoesNotDrainRows(t *testing.T) {
	const child = "PUREGO_SQLITE_TEST_READONLY_EXEC"
	if os.Getenv(child) != "1" {
		// Keep a regression from leaving an unbounded SQLite call in this process.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStmtExecReadOnlyDoesNotDrainRows$")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, ctx.Err(), "read-only Exec did not return promptly: %s", out)
		require.NoError(t, err, "%s", out)
		return
	}

	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	stmt, err := db.Prepare("WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c) SELECT x FROM c")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stmt.Close()) })
	_, err = stmt.Exec()
	require.NoError(t, err)
}
