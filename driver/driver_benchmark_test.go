package driver

import (
	"database/sql/driver"
	"fmt"
	"testing"
)

type benchmarkRows struct {
	remaining int
}

func (r *benchmarkRows) Next() bool { r.remaining--; return r.remaining >= 0 }
func (r *benchmarkRows) Scan(dest ...any) error {
	for i := range dest {
		*(dest[i].(*any)) = fmt.Sprintf("https://example.test/history/%d/2024-01-02T03:04:05Z", i)
	}
	return nil
}
func (r *benchmarkRows) Columns() ([]string, error)         { return nil, nil }
func (r *benchmarkRows) ColumnDeclTypes() ([]string, error) { return nil, nil }
func (r *benchmarkRows) Err() error                         { return nil }
func (r *benchmarkRows) Close() error                       { return nil }

// BenchmarkDriverRowsHistoryText models a text-heavy history query. It uses
// date-shaped URL text to catch accidental content-based timestamp parsing.
func BenchmarkDriverRowsHistoryText(b *testing.B) {
	for i := 0; i < b.N; i++ {
		r := &driverRows{rows: &benchmarkRows{remaining: 1}}
		dest := make([]driver.Value, 5)
		if err := r.Next(dest); err != nil {
			b.Fatal(err)
		}
	}
}
