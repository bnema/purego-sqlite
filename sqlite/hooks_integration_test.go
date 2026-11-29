//go:build integration

package sqlite

import (
	"errors"
	"path/filepath"
	"testing"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/require"
)

func TestConnectionHooks(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()); require.Zero(t, hookRegistry.len()) })
	exec := func(q string) { t.Helper(); _, err := db.Exec(q); require.NoError(t, err) }
	exec("CREATE TABLE t(v)")
	commits, rollbacks, updates, progress, auth := 0, 0, 0, 0, 0
	require.NoError(t, db.CommitHook(func() bool { commits++; return false }))
	require.NoError(t, db.RollbackHook(func() { rollbacks++ }))
	require.NoError(t, db.UpdateHook(func(op int, name, table string, rowid int64) {
		updates++
		require.EqualValues(t, capi.SQLITE_INSERT, op)
		require.Equal(t, "main", name)
		require.Equal(t, "t", table)
		require.Positive(t, rowid)
	}))
	require.NoError(t, db.ProgressHandler(1, func() bool { progress++; return false }))
	require.NoError(t, db.SetAuthorizer(func(action int, a, b, c, d string) AuthResult {
		if action == capi.SQLITE_INSERT {
			auth++
			require.Equal(t, "t", a)
			require.Empty(t, b)
			require.Equal(t, "main", c)
			require.Empty(t, d)
		}
		return AuthOK
	}))
	exec("INSERT INTO t VALUES(1)")
	exec("BEGIN; INSERT INTO t VALUES(2); ROLLBACK")
	require.Equal(t, 1, commits)
	require.Equal(t, 1, rollbacks)
	require.Equal(t, 2, updates)
	require.Equal(t, 2, auth)
	require.Positive(t, progress)
	require.NoError(t, db.CommitHook(func() bool { return true }))
	_, err = db.Exec("INSERT INTO t VALUES(3)")
	require.ErrorIs(t, err, ErrConstraint)
	require.Equal(t, 2, rollbacks)
	require.NoError(t, db.CommitHook(nil))
	require.NoError(t, db.RollbackHook(nil))
	require.NoError(t, db.UpdateHook(nil))
	require.NoError(t, db.ProgressHandler(0, nil))
	require.NoError(t, db.SetAuthorizer(nil))
	require.Zero(t, hookRegistry.len())
	exec("INSERT INTO t VALUES(4)")
	require.Equal(t, 3, updates)
	require.NoError(t, db.RollbackHook(func() { rollbacks++ }))
	exec("BEGIN; INSERT INTO t VALUES(5)")
	require.NoError(t, db.Close())
}

// Panics from callbacks outside Step must surface on the call that ran them.
func TestCallbackPanicAttribution(t *testing.T) {
	cause := errors.New("hook failed")
	open := func(t *testing.T) *Conn {
		t.Helper()
		db, err := Open(":memory:")
		require.NoError(t, err)
		_, err = db.Exec("CREATE TABLE t(v)")
		require.NoError(t, err)
		return db
	}
	assertPanic := func(t *testing.T, err error) {
		t.Helper()
		var p *CallbackPanicError
		require.ErrorAs(t, err, &p)
		require.ErrorIs(t, err, cause)
	}

	t.Run("exec leaves statement idle", func(t *testing.T) {
		db := open(t)
		defer db.Close()
		require.NoError(t, db.UpdateHook(func(int, string, string, int64) { panic(cause) }))
		s, err := db.Prepare("INSERT INTO t VALUES(1), (2) RETURNING v")
		require.NoError(t, err)
		defer s.Close()
		_, err = s.Exec()
		assertPanic(t, err)
		require.False(t, s.Busy())
		require.True(t, db.Autocommit())
		_, err = db.Prepare("SELECT 1")
		require.NoError(t, err)
	})

	t.Run("reset", func(t *testing.T) {
		db := open(t)
		defer db.Close()
		require.NoError(t, db.CommitHook(func() bool { panic(cause) }))
		s, err := db.Prepare("INSERT INTO t VALUES(1)")
		require.NoError(t, err)
		defer s.Close()
		_, err = s.Step()
		assertPanic(t, err)
		require.NoError(t, db.CommitHook(nil))
		var other *CallbackPanicError
		err = s.Reset()
		require.False(t, errors.As(err, &other), "panic reported twice: %v", err)
		_, err = db.Prepare("SELECT 1")
		require.NoError(t, err)
	})

	t.Run("close", func(t *testing.T) {
		db := open(t)
		require.NoError(t, db.RollbackHook(func() { panic(cause) }))
		_, err := db.Exec("BEGIN; INSERT INTO t VALUES(1)")
		require.NoError(t, err)
		called := false
		require.NoError(t, db.RollbackHook(func() { called = true; panic(cause) }))
		err = db.Close()
		if !called {
			t.Skip("this SQLite does not run the rollback hook on close")
		}
		assertPanic(t, err)
	})
}

func TestHookPanics(t *testing.T) {
	for _, kind := range []string{"commit", "rollback", "update", "progress", "authorizer"} {
		t.Run(kind, func(t *testing.T) {
			db, err := Open(":memory:")
			require.NoError(t, err)
			defer db.Close()
			_, err = db.Exec("CREATE TABLE t(v)")
			require.NoError(t, err)
			cause := errors.New(kind)
			q := "INSERT INTO t VALUES(1)"
			var want error
			switch kind {
			case "commit":
				require.NoError(t, db.CommitHook(func() bool { panic(cause) }))
				want = ErrConstraint
			case "rollback":
				require.NoError(t, db.RollbackHook(func() { panic(cause) }))
				q = "BEGIN; ROLLBACK"
			case "update":
				require.NoError(t, db.UpdateHook(func(int, string, string, int64) { panic(cause) }))
			case "progress":
				require.NoError(t, db.ProgressHandler(1, func() bool { panic(cause) }))
				want = ErrInterrupt
			case "authorizer":
				require.NoError(t, db.SetAuthorizer(func(int, string, string, string, string) AuthResult { panic(cause) }))
				want = ErrAuth
			}
			if kind == "authorizer" {
				_, err = db.Prepare(q)
			} else {
				_, err = db.Exec(q)
			}
			var p *CallbackPanicError
			require.ErrorAs(t, err, &p)
			require.ErrorIs(t, err, cause)
			if want != nil {
				require.ErrorIs(t, err, want)
			}
		})
	}
}

func TestBusyHandlerContention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "busy.db")
	a, err := Open(path)
	require.NoError(t, err)
	defer a.Close()
	b, err := Open(path)
	require.NoError(t, err)
	defer b.Close()
	_, err = a.Exec("CREATE TABLE t(v); BEGIN IMMEDIATE")
	require.NoError(t, err)
	var counts []int
	require.NoError(t, b.BusyHandler(func(n int) bool { counts = append(counts, n); return n < 2 }))
	_, err = b.Exec("INSERT INTO t VALUES(1)")
	require.ErrorIs(t, err, ErrBusy)
	require.Equal(t, []int{0, 1, 2}, counts)
	cause := errors.New("busy panic")
	require.NoError(t, b.BusyHandler(func(int) bool { panic(cause) }))
	_, err = b.Exec("INSERT INTO t VALUES(1)")
	var p *CallbackPanicError
	require.ErrorAs(t, err, &p)
	require.ErrorIs(t, err, cause)
	require.ErrorIs(t, err, ErrBusy)
	require.NoError(t, b.BusyTimeout(0))
	require.Zero(t, hookRegistry.len())
	_, err = b.Exec("INSERT INTO t VALUES(1)")
	require.ErrorIs(t, err, ErrBusy)
	require.NotErrorIs(t, err, cause)
	require.NoError(t, b.BusyHandler(nil))
}

func TestHookScale(t *testing.T) {
	stub(t, &commitCallback, newCallbackOnce[capi.Sqlite3CommitHookCallback1](callCommit))
	alloc := allocateCallback
	n := 0
	stub(t, &allocateCallback, func(fn any) uintptr { n++; return alloc(fn) })
	db, err := Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	for range 5000 {
		require.NoError(t, db.CommitHook(func() bool { return false }))
		require.Equal(t, 1, hookRegistry.len())
	}
	require.Equal(t, 1, n)
	require.NoError(t, db.Close())
	require.Zero(t, hookRegistry.len())
}
