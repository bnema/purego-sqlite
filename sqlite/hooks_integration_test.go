//go:build integration

package sqlite

import (
	"errors"
	"path/filepath"
	"testing"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/assert"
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
		// assert, not require: FailNow cannot unwind through C frames.
		updates++
		assert.EqualValues(t, capi.SQLITE_INSERT, op)
		assert.Equal(t, "main", name)
		assert.Equal(t, "t", table)
		assert.Positive(t, rowid)
	}))
	require.NoError(t, db.ProgressHandler(1, func() bool { progress++; return false }))
	require.NoError(t, db.SetAuthorizer(func(action int, a, b, c, d string) AuthResult {
		if action == capi.SQLITE_INSERT {
			auth++
			assert.Equal(t, "t", a)
			assert.Empty(t, b)
			assert.Equal(t, "main", c)
			assert.Empty(t, d)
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
	require.Equal(t, 2, rollbacks)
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

	// INSERT ... RETURNING runs on the first step; the autocommit commit, and so
	// the commit hook, runs when the statement is reset or finalized.
	const returning = "INSERT INTO t VALUES(1) RETURNING v"
	for _, tc := range []struct {
		name string
		run  func(t *testing.T, db *Conn) error
	}{
		{"reset", func(t *testing.T, db *Conn) error {
			s, err := db.Prepare(returning)
			require.NoError(t, err)
			defer s.Close()
			row, err := s.Step()
			require.True(t, row)
			require.NoError(t, err)
			return s.Reset()
		}},
		{"stmt close", func(t *testing.T, db *Conn) error {
			s, err := db.Prepare(returning)
			require.NoError(t, err)
			row, err := s.Step()
			require.True(t, row)
			require.NoError(t, err)
			return s.Close()
		}},
		{"owning rows close", func(t *testing.T, db *Conn) error {
			rows, err := db.Query(returning)
			require.NoError(t, err)
			require.True(t, rows.Next(), "%v", rows.Err())
			return rows.Close()
		}},
		{"rows close", func(t *testing.T, db *Conn) error {
			s, err := db.Prepare(returning)
			require.NoError(t, err)
			defer s.Close()
			rows, err := s.Query()
			require.NoError(t, err)
			require.True(t, rows.Next(), "%v", rows.Err())
			return rows.Close()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := open(t)
			defer db.Close()
			require.NoError(t, db.CommitHook(func() bool { panic(cause) }))
			assertPanic(t, tc.run(t, db))
			require.NoError(t, db.CommitHook(nil))
			s, err := db.Prepare("SELECT 1")
			require.NoError(t, err, "panic reported on a later call")
			require.NoError(t, s.Close())
		})
	}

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
	_, err = b.Exec("INSERT INTO t VALUES(1)")
	require.ErrorIs(t, err, ErrBusy)
	require.NotErrorIs(t, err, cause)
	require.NoError(t, b.BusyHandler(nil))
}

// Busy handlers also run outside statements, here during a backup step; the
// panic surfaces on that call.
func TestBusyHandlerPanicOutsideStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "busy.db")
	holder, err := Open(path)
	require.NoError(t, err)
	defer holder.Close()
	_, err = holder.Exec("CREATE TABLE t(v); BEGIN IMMEDIATE")
	require.NoError(t, err)
	dst, err := Open(path)
	require.NoError(t, err)
	defer dst.Close()
	src, err := Open(":memory:")
	require.NoError(t, err)
	defer src.Close()
	cause := errors.New("busy panic")
	require.NoError(t, dst.BusyHandler(func(int) bool { panic(cause) }))
	bk, err := dst.Backup("main", src, "main")
	require.NoError(t, err)
	_, err = bk.Step(-1)
	var p *CallbackPanicError
	require.ErrorAs(t, err, &p)
	require.ErrorIs(t, err, cause)
	require.ErrorIs(t, err, ErrBusy)
	// Close reports the step's busy error again, but not the panic.
	err = bk.Close()
	require.ErrorIs(t, err, ErrBusy)
	require.False(t, errors.As(err, &p), "panic reported twice: %v", err)
	_, err = dst.Prepare("SELECT 1")
	require.NoError(t, err, "panic reported on a later call")
}

// Closing a write blob commits the autocommit transaction and runs the commit hook.
func TestCommitHookPanicOnBlobClose(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE t(b); INSERT INTO t VALUES(zeroblob(4))")
	require.NoError(t, err)
	cause := errors.New("commit panic")
	require.NoError(t, db.CommitHook(func() bool { panic(cause) }))
	b, err := db.BlobOpen("main", "t", "b", 1, true)
	require.NoError(t, err)
	require.NoError(t, b.Write([]byte{1, 2, 3, 4}, 0))
	err = b.Close()
	var p *CallbackPanicError
	require.ErrorAs(t, err, &p)
	require.ErrorIs(t, err, cause)
	require.NoError(t, db.CommitHook(nil))
	_, err = db.Prepare("SELECT 1")
	require.NoError(t, err)
}

// Opening a blob on a locked database runs the busy handler.
func TestBusyHandlerPanicOnBlobOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blob.db")
	holder, err := Open(path)
	require.NoError(t, err)
	defer holder.Close()
	_, err = holder.Exec("CREATE TABLE t(b); INSERT INTO t VALUES(zeroblob(4)); BEGIN EXCLUSIVE")
	require.NoError(t, err)
	db, err := Open(path)
	require.NoError(t, err)
	defer db.Close()
	cause := errors.New("busy panic")
	require.NoError(t, db.BusyHandler(func(int) bool { panic(cause) }))
	b, err := db.BlobOpen("main", "t", "b", 1, false)
	require.Nil(t, b)
	var p *CallbackPanicError
	require.ErrorAs(t, err, &p)
	require.ErrorIs(t, err, cause)
	require.ErrorContains(t, err, "database is locked")
	require.NoError(t, db.BusyHandler(nil))
	_, err = holder.Exec("COMMIT")
	require.NoError(t, err)
	_, err = db.Prepare("SELECT 1")
	require.NoError(t, err, "panic reported on a later call")
}
