package sqlite

import (
	"testing"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/require"
)

func TestInFlightHookMutation(t *testing.T) {
	db := fakeConn()
	t.Cleanup(func() {
		for kind := range db.ownedHooks {
			db.releaseHook(kind)
		}
	})
	stub(t, &commitCallback, func() uintptr { return 1 })
	stub(t, &progressCallback, func() uintptr { return 2 })
	var commit, progress uintptr
	stub(t, &capi.Sqlite3CommitHook, func(_ unsafe.Pointer, cb, id uintptr) unsafe.Pointer {
		if commit != 0 {
			_, ok := hookRegistry.get(commit)
			require.True(t, ok)
		}
		commit = id
		return nil
	})
	stub(t, &capi.Sqlite3ProgressHandler, func(_ unsafe.Pointer, _ int32, cb, id uintptr) {
		if progress != 0 {
			_, ok := hookRegistry.get(progress)
			require.True(t, ok)
		}
		progress = id
	})
	require.NoError(t, db.CommitHook(func() bool { require.NoError(t, db.CommitHook(func() bool { return true })); return false }))
	old := commit
	require.Zero(t, callCommit(old))
	_, ok := hookRegistry.get(old)
	require.False(t, ok)
	require.EqualValues(t, 1, callCommit(commit))
	require.NoError(t, db.ProgressHandler(1, func() bool { require.NoError(t, db.ProgressHandler(0, nil)); return false }))
	old = progress
	require.Zero(t, callProgress(old))
	_, ok = hookRegistry.get(old)
	require.False(t, ok)
	require.Zero(t, progress)
}
