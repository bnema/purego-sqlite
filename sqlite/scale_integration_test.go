//go:build integration

package sqlite

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Registrations share one native trampoline per role, so 5000 of them stay
// well below purego's callback limit, and Close releases every payload.
func TestCallbackRegistrationScale(t *testing.T) {
	const n = 5000
	for _, tc := range []struct {
		name     string
		register func(db *Conn, i int) error
		live     func() int // payloads alive while the Conn is open
		want     int
	}{
		{"scalar", func(db *Conn, i int) error {
			return db.CreateFunction(fmt.Sprintf("go_scale_%d", i), 0, 0, func(*Context, []*Value) {})
		}, scalarFunctions.len, n},
		{"aggregate", func(db *Conn, i int) error {
			return db.CreateAggregate(fmt.Sprintf("go_agg_%d", i), 1, 0, func() Aggregate { return testAggregate{} })
		}, aggregateFunctions.len, n},
		{"collation", func(db *Conn, i int) error {
			return db.CreateCollation(fmt.Sprintf("go_coll_%d", i), strings.Compare)
		}, collations.len, n},
		// Replacing a hook releases the previous payload.
		{"hook", func(db *Conn, _ int) error {
			return db.CommitHook(func() bool { return false })
		}, hookRegistry.len, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := tc.live()
			db, err := Open(":memory:")
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			for i := range n {
				require.NoError(t, tc.register(db, i))
			}
			require.Equal(t, before+tc.want, tc.live())
			require.NoError(t, db.Close())
			require.Equal(t, before, tc.live())
			require.Zero(t, aggregateInstances.len())
		})
	}
}
