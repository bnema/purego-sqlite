//go:build integration

package sqlite_test

import (
	"errors"
	"path/filepath"
	"testing"

	"bnema.dev/purego-sqlite/internal/capi"
	"bnema.dev/purego-sqlite/sqlite"
	"github.com/stretchr/testify/require"
)

func TestConstraintErrors(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec("CREATE TABLE t (n INTEGER UNIQUE); INSERT INTO t VALUES (1);")
	require.NoError(t, err)

	for name, exec := range map[string]func() error{
		"exec":     func() error { _, err := db.Exec("INSERT INTO t VALUES (1)"); return err },
		"prepared": func() error { _, err := db.Exec("INSERT INTO t VALUES (?)", 1); return err },
	} {
		t.Run(name, func(t *testing.T) {
			err := exec()
			require.ErrorIs(t, err, sqlite.ErrConstraintUnique)
			require.ErrorIs(t, err, sqlite.ErrConstraint)
			require.False(t, errors.Is(err, sqlite.ErrConstraintForeignKey))
			var sqliteErr *sqlite.Error
			require.ErrorAs(t, err, &sqliteErr)
			require.Equal(t, sqlite.SQLITE_CONSTRAINT, sqliteErr.Code)
			require.Equal(t, sqlite.SQLITE_CONSTRAINT_UNIQUE, sqliteErr.ExtendedCode)
			require.Contains(t, sqliteErr.Error(), "UNIQUE constraint failed")
		})
	}
}

func TestBusyError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "busy.db")
	a, err := sqlite.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, a.Close()) })
	b, err := sqlite.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, b.Close()) })
	_, err = a.Exec("CREATE TABLE t (n INTEGER)")
	require.NoError(t, err)

	_, err = a.Exec("BEGIN IMMEDIATE")
	require.NoError(t, err)
	_, err = b.Exec("BEGIN IMMEDIATE")
	require.ErrorIs(t, err, sqlite.ErrBusy)
	require.False(t, errors.Is(err, sqlite.ErrLocked))
	_, err = a.Exec("ROLLBACK")
	require.NoError(t, err)
}

// TestSentinelMessages keeps the generated sentinel messages in sync with the
// loaded library's sqlite3_errstr.
func TestSentinelMessages(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	for _, sentinel := range []*sqlite.Error{
		sqlite.ErrError, sqlite.ErrInternal, sqlite.ErrPerm, sqlite.ErrAbort, sqlite.ErrBusy,
		sqlite.ErrLocked, sqlite.ErrNoMem, sqlite.ErrReadonly, sqlite.ErrInterrupt, sqlite.ErrIoerr,
		sqlite.ErrCorrupt, sqlite.ErrNotfound, sqlite.ErrFull, sqlite.ErrCantopen, sqlite.ErrProtocol,
		sqlite.ErrEmpty, sqlite.ErrSchema, sqlite.ErrToobig, sqlite.ErrConstraint, sqlite.ErrMismatch,
		sqlite.ErrMisuse, sqlite.ErrNolfs, sqlite.ErrAuth, sqlite.ErrFormat, sqlite.ErrRange,
		sqlite.ErrNotadb, sqlite.ErrNotice, sqlite.ErrWarning,
	} {
		require.Equal(t, capi.Sqlite3Errstr(int32(sentinel.Code)), sentinel.Msg, "code %d", sentinel.Code)
	}
}

func TestOpenErrorWithoutExtendedCodes(t *testing.T) {
	_, err := sqlite.Open(filepath.Join(t.TempDir(), "missing", "db.sqlite"))
	require.ErrorIs(t, err, sqlite.ErrCantopen)
	var sqliteErr *sqlite.Error
	require.ErrorAs(t, err, &sqliteErr)
	require.Equal(t, sqlite.SQLITE_CANTOPEN, sqliteErr.Code)
}
