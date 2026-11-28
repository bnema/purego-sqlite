//go:build integration

package sqlite

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/require"
)

func TestGoCollation(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()); require.Zero(t, collations.len()) })
	require.NoError(t, db.CreateCollation("go_order", func(a, b string) int { return 7 * strings.Compare(b, a) }))
	sql := `SELECT v FROM (SELECT 'a' AS v UNION ALL SELECT 'B' UNION ALL SELECT 'c') ORDER BY v COLLATE go_order`
	ordered := func(want string) {
		r, err := db.Query(sql)
		require.NoError(t, err)
		defer r.Close()
		var got string
		for r.Next() {
			var s string
			require.NoError(t, r.Scan(&s))
			got += s
		}
		require.NoError(t, r.Err())
		require.Equal(t, want, got)
	}
	ordered("caB")
	active, err := db.Query(sql)
	require.NoError(t, err)
	defer active.Close()
	require.True(t, active.Next())
	require.ErrorIs(t, db.CreateCollation("go_order", strings.Compare), ErrBusy)
	require.Equal(t, 1, collations.len())
	require.NoError(t, active.Close())
	ordered("caB")
	require.NoError(t, db.CreateCollation("go_order", func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }))
	require.Equal(t, 1, collations.len())
	ordered("aBc")
	require.NoError(t, db.CreateCollation("go_order", nil))
	require.Zero(t, collations.len())
	_, err = db.Prepare(sql)
	require.Error(t, err)
	cause := errors.New("comparison failed")
	require.NoError(t, db.CreateCollation("go_order", func(string, string) int { panic(cause) }))
	s, err := db.Prepare(sql)
	require.NoError(t, err)
	defer s.Close()
	row, err := s.Step()
	require.False(t, row)
	var p *CallbackPanicError
	require.ErrorAs(t, err, &p)
	require.ErrorIs(t, err, cause)
	require.ErrorIs(t, err, ErrInterrupt)
}

func TestGoCollationScale(t *testing.T) {
	stub(t, &collationCallback, newCallbackOnce[capi.Sqlite3CreateCollationV2Callback1](compareCollation))
	stub(t, &collationDestroy, newCallbackOnce[capi.Sqlite3CreateCollationV2Callback2](collations.remove))
	alloc := allocateCallback
	n := 0
	stub(t, &allocateCallback, func(fn any) uintptr { n++; return alloc(fn) })
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	for i := range 5000 {
		require.NoError(t, db.CreateCollation(fmt.Sprintf("go_coll_%d", i), strings.Compare))
	}
	require.Equal(t, 2, n)
	require.Equal(t, 5000, collations.len())
	require.NoError(t, db.Close())
	require.Zero(t, collations.len())
}

func TestGoCollationThreadedSort(t *testing.T) {
	if testing.Short() {
		t.Skip("large file-backed sort")
	}
	db, err := Open(filepath.Join(t.TempDir(), "sort.db"))
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`PRAGMA threads=4; PRAGMA temp_store=FILE; PRAGMA cache_size=-1024;
 CREATE TABLE t(v); WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<200000)
 INSERT INTO t SELECT printf('%06d',200001-i)||hex(randomblob(64)) FROM n;`)
	require.NoError(t, err)
	var comparisons atomic.Int64
	require.NoError(t, db.CreateCollation("go_order", func(a, b string) int { comparisons.Add(1); return strings.Compare(a, b) }))
	r, err := db.Query("SELECT v FROM t ORDER BY v COLLATE go_order")
	require.NoError(t, err)
	defer r.Close()
	n := 0
	prev := ""
	for r.Next() {
		var v string
		require.NoError(t, r.Scan(&v))
		if prev >= v {
			t.Fatalf("out of order at row %d", n)
		}
		prev = v
		n++
	}
	require.NoError(t, r.Err())
	require.Equal(t, 200000, n)
	require.Positive(t, comparisons.Load())
}
