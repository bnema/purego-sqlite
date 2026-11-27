package driver

import (
	"context"
	sqldriver "database/sql/driver"
	"io"
	"sync/atomic"
	"testing"

	"bnema.dev/purego-sqlite/sqlite/sqliteiface"
)

type contextBenchmarkDB struct {
	prepares, closes int
	interrupts       atomic.Int64
}

func (d *contextBenchmarkDB) Prepare(string) (sqliteiface.Stmt, error) {
	d.prepares++
	return &contextBenchmarkStmt{db: d}, nil
}
func (d *contextBenchmarkDB) Exec(string, ...any) (sqliteiface.Result, error) {
	return contextBenchmarkResult{}, nil
}
func (d *contextBenchmarkDB) Query(string, ...any) (sqliteiface.Rows, error) {
	return &contextBenchmarkRows{remaining: 1}, nil
}
func (d *contextBenchmarkDB) Interrupt()   { d.interrupts.Add(1) }
func (d *contextBenchmarkDB) Close() error { return nil }

type contextBenchmarkStmt struct{ db *contextBenchmarkDB }

func (s *contextBenchmarkStmt) Exec(...any) (sqliteiface.Result, error) {
	return contextBenchmarkResult{}, nil
}
func (s *contextBenchmarkStmt) Query(...any) (sqliteiface.Rows, error) {
	return &contextBenchmarkRows{remaining: 1}, nil
}
func (s *contextBenchmarkStmt) NumInput() int { return 0 }
func (s *contextBenchmarkStmt) Close() error  { s.db.closes++; return nil }

type contextBenchmarkRows struct{ remaining int }

func (r *contextBenchmarkRows) Next() bool                         { r.remaining--; return r.remaining >= 0 }
func (r *contextBenchmarkRows) Scan(...any) error                  { return nil }
func (r *contextBenchmarkRows) Columns() ([]string, error)         { return []string{"n"}, nil }
func (r *contextBenchmarkRows) ColumnDeclTypes() ([]string, error) { return nil, nil }
func (r *contextBenchmarkRows) Err() error                         { return nil }
func (r *contextBenchmarkRows) Close() error                       { return nil }

type contextBenchmarkResult struct{}

func (contextBenchmarkResult) LastInsertId() (int64, error) { return 0, nil }
func (contextBenchmarkResult) RowsAffected() (int64, error) { return 0, nil }

func BenchmarkContextQueryDirectVsLegacy(b *testing.B) {
	b.Run("direct", func(b *testing.B) {
		db := &contextBenchmarkDB{}
		c := &conn{db: db}
		args := []sqldriver.NamedValue(nil)
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rows, err := c.QueryContext(context.Background(), "SELECT 1", args)
			if err != nil {
				b.Fatal(err)
			}
			var dest [1]sqldriver.Value
			if err := rows.Next(dest[:]); err != nil && err != io.EOF {
				b.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(db.prepares)/float64(b.N), "fallback-prepares/op")
		b.ReportMetric(float64(db.closes)/float64(b.N), "fallback-closes/op")
	})
	b.Run("legacy-fallback", func(b *testing.B) {
		db := &contextBenchmarkDB{}
		c := &conn{db: db}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			s, err := c.Prepare("SELECT 1")
			if err != nil {
				b.Fatal(err)
			}
			//lint:ignore SA1019 benchmark deliberately emulates database/sql's legacy fallback
			rows, err := s.Query(nil)
			if err != nil {
				b.Fatal(err)
			}
			var dest [1]sqldriver.Value
			if err := rows.Next(dest[:]); err != nil && err != io.EOF {
				b.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				b.Fatal(err)
			}
			if err := s.Close(); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(db.prepares)/float64(b.N), "fallback-prepares/op")
		b.ReportMetric(float64(db.closes)/float64(b.N), "fallback-closes/op")
	})
}
