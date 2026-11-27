//go:generate sh -c "go run ./cmd/sqlitegen --header \"${DOLLAR}{SQLITE_HEADER:-cmd/sqlitegen/sqlite3.h}\""
//go:generate go run github.com/vektra/mockery/v3@v3.9.2

package puregosqlite
