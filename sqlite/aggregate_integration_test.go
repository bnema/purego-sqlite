//go:build integration

package sqlite

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/require"
)

type testAggregate struct {
	step  func(*Context, []*Value)
	final func(*Context)
}

func (a testAggregate) Step(ctx *Context, args []*Value) { a.step(ctx, args) }
func (a testAggregate) Final(ctx *Context)               { a.final(ctx) }

func TestAggregateFunction(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, db.Close())
		require.Zero(t, aggregateFunctions.len())
		require.Zero(t, aggregateInstances.len())
	})
	_, err = db.Exec("CREATE TABLE t(g, n); INSERT INTO t VALUES (1, 2), (1, 3), (2, 7)")
	require.NoError(t, err)
	factories, steps, finals := 0, 0, 0
	factory := func() Aggregate {
		factories++
		var sum int64
		return testAggregate{func(_ *Context, a []*Value) { steps++; sum += a[0].Int64() }, func(c *Context) { finals++; c.ResultInt64(sum) }}
	}
	require.NoError(t, db.CreateAggregate("go_sum", 1, SQLITE_DETERMINISTIC, factory))
	for _, tc := range []struct {
		sql  string
		want []int64
	}{
		{"SELECT go_sum(n) FROM t", []int64{12}},
		{"SELECT go_sum(n) FROM t GROUP BY g ORDER BY g", []int64{5, 7}},
		{"SELECT go_sum(n) FROM t WHERE 0", []int64{0}},
	} {
		r, err := db.Query(tc.sql)
		require.NoError(t, err)
		var got []int64
		for r.Next() {
			var n int64
			require.NoError(t, r.Scan(&n))
			got = append(got, n)
		}
		require.NoError(t, r.Err())
		require.NoError(t, r.Close())
		require.Equal(t, tc.want, got)
	}
	require.Equal(t, 4, factories)
	require.Equal(t, 6, steps)
	require.Equal(t, 4, finals)
	for _, reset := range []bool{true, false} {
		s, err := db.Prepare("SELECT go_sum(n) FROM t GROUP BY g")
		require.NoError(t, err)
		row, err := s.Step()
		require.NoError(t, err)
		require.True(t, row)
		if reset {
			require.NoError(t, s.Reset())
			require.Zero(t, aggregateInstances.len())
		}
		require.NoError(t, s.Close())
		require.Zero(t, aggregateInstances.len())
	}
	require.NoError(t, db.CreateAggregate("go_sum", 1, 0, func() Aggregate {
		var text string
		return testAggregate{func(_ *Context, a []*Value) { text += a[0].Text() }, func(c *Context) { c.ResultText(text) }}
	}))
	require.Equal(t, 1, aggregateFunctions.len())
	r, err := db.Query("SELECT go_sum(?)", "a\x00b")
	require.NoError(t, err)
	require.True(t, r.Next())
	var text string
	require.NoError(t, r.Scan(&text))
	require.Equal(t, "a\x00b", text)
	require.NoError(t, r.Close())
	require.NoError(t, db.CreateAggregate("go_sum", 1, 0, nil))
	require.Zero(t, aggregateFunctions.len())
	_, err = db.Prepare("SELECT go_sum(1)")
	require.Error(t, err)
	require.Error(t, db.CreateAggregate(strings.Repeat("x", 256), 1, 0, factory))
	require.Zero(t, aggregateFunctions.len())
	require.NoError(t, db.CreateAggregate("go_sum", 1, 0, factory))
}

func TestAggregatePanic(t *testing.T) {
	for _, where := range []string{"step", "final", "empty final", "factory"} {
		t.Run(where, func(t *testing.T) {
			db, err := Open(":memory:")
			require.NoError(t, err)
			defer db.Close()
			cause := errors.New("aggregate panic")
			require.NoError(t, db.CreateAggregate("go_fail", 1, 0, func() Aggregate {
				if where == "factory" {
					panic(cause)
				}
				return testAggregate{func(*Context, []*Value) {
					if where == "step" {
						panic(cause)
					}
				}, func(c *Context) {
					if where == "step" {
						t.Error("Final called after failed Step")
					}
					c.ResultInt64(99)
					panic(cause)
				}}
			}))
			sql := "SELECT go_fail(1)"
			if where == "empty final" {
				sql += " WHERE 0"
			}
			s, err := db.Prepare(sql)
			require.NoError(t, err)
			row, err := s.Step()
			require.False(t, row)
			var captured *CallbackPanicError
			var sqliteErr *Error
			require.ErrorAs(t, err, &captured)
			require.ErrorAs(t, err, &sqliteErr)
			require.ErrorIs(t, err, cause)
			require.Contains(t, sqliteErr.Msg, "panic in Go aggregate")
			_ = s.Close()
			require.Zero(t, aggregateInstances.len())
		})
	}
}

func TestAggregateAbortedInput(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	steps, finals := 0, 0
	require.NoError(t, db.CreateAggregate("go_sum", 1, 0, func() Aggregate {
		return testAggregate{func(*Context, []*Value) { steps++ }, func(*Context) { finals++ }}
	}))
	cause := errors.New("abort after first input")
	require.NoError(t, db.CreateFunction("go_input", 1, 0, func(c *Context, args []*Value) {
		if args[0].Int64() == 2 {
			panic(cause)
		}
		c.ResultInt64(args[0].Int64())
	}))
	stmt, err := db.Prepare("WITH t(n) AS (VALUES (1), (2)) SELECT go_sum(go_input(n)) FROM t")
	require.NoError(t, err)
	defer stmt.Close()
	row, err := stmt.Step()
	require.False(t, row)
	require.ErrorIs(t, err, cause)
	require.Equal(t, 1, steps)
	_ = stmt.Close()
	require.Equal(t, 1, finals)
	require.Zero(t, aggregateInstances.len())
}

func TestAggregateRegistrationScale(t *testing.T) {
	stub(t, &aggregateStep, newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback2](callAggregateStep))
	stub(t, &aggregateFinal, newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback3](callAggregateFinal))
	stub(t, &aggregateDestroy, newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback4](aggregateFunctions.remove))
	allocate := allocateCallback
	n := 0
	stub(t, &allocateCallback, func(fn any) uintptr { n++; return allocate(fn) })
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	factory := func() Aggregate { return testAggregate{} }
	for i := range 5000 {
		require.NoError(t, db.CreateAggregate(fmt.Sprintf("go_agg_%d", i), 1, 0, factory))
	}
	require.Equal(t, 5000, aggregateFunctions.len())
	require.Equal(t, 3, n)
	require.NoError(t, db.Close())
	require.Zero(t, aggregateFunctions.len())
	require.Zero(t, aggregateInstances.len())
}
