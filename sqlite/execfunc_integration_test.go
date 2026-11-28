//go:build integration

package sqlite

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExecFunc(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	run := func(sql string, fn func([]string, []*string) bool) error {
		t.Helper()
		err := db.ExecFunc(sql, fn)
		require.Zero(t, execCallbacks.len())
		return err
	}
	var cols [][]string
	var rows [][]*string
	require.NoError(t, run(`SELECT 1 AS a, NULL AS b UNION ALL SELECT 2, ''; SELECT 'last' AS c`, func(c []string, v []*string) bool {
		cols = append(cols, c)
		rows = append(rows, v)
		return false
	}))
	require.Equal(t, [][]string{{"a", "b"}, {"a", "b"}, {"c"}}, cols)
	require.Equal(t, "1", *rows[0][0])
	require.Nil(t, rows[0][1])
	require.Equal(t, "2", *rows[1][0])
	require.Empty(t, *rows[1][1])
	require.Equal(t, "last", *rows[2][0])
	require.NoError(t, run("SELECT 1 WHERE 0", func([]string, []*string) bool { t.Error("unexpected row"); return true }))
	require.NoError(t, run("PRAGMA empty_result_callbacks=ON; SELECT 1 WHERE 0", func([]string, []*string) bool {
		t.Error("unexpected metadata-only callback")
		return true
	}))
	require.NoError(t, run("SELECT 1", nil))
	calls := 0
	require.ErrorIs(t, run("SELECT 1 UNION ALL SELECT 2; CREATE TABLE skipped(x)", func([]string, []*string) bool { calls++; return true }), ErrAbort)
	require.Equal(t, 1, calls)
	err = run("SELECT * FROM skipped", nil)
	require.ErrorContains(t, err, "no such table: skipped")
	cause := errors.New("row panic")
	err = run("SELECT 1", func([]string, []*string) bool { panic(cause) })
	var p *CallbackPanicError
	require.ErrorAs(t, err, &p)
	require.ErrorIs(t, err, ErrAbort)
	require.ErrorIs(t, err, cause)
	err = run("SELEC 1", nil)
	require.ErrorContains(t, err, "syntax error")
	require.ErrorIs(t, run("SELECT 1\x00", nil), ErrMisuse)
	var nested string
	require.NoError(t, run("SELECT 1", func([]string, []*string) bool {
		if err := db.ExecFunc("SELECT 2", func(_ []string, v []*string) bool { nested = *v[0]; return false }); err != nil {
			panic(err)
		}
		return false
	}))
	require.Equal(t, "2", nested)
}
