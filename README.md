# purego-sqlite

Go bindings for [SQLite](https://sqlite.org/) via [purego](https://github.com/bnema/purego) instead of cgo.

Linux only. `CGO_ENABLED=0`.

> [!WARNING]
> This library is early stage. The `database/sql` driver covers common operations, and the public API may change.

## Architecture

`sqlitegen` generates purego function bindings and variadic wrappers in
`internal/capi` from the vendored `sqlite3.h`. These bindings are not a public API.
The `sqlite` package loads the
SQLite shared library once and calls those bindings directly. It exposes
concrete connection, statement, row, and result types.

The `database/sql` adapter uses `sqlite/sqliteiface`, which provides mockable
interfaces for the same operations. Mockery generates their implementations
for tests in `sqlite/mocks`.

## Usage

### database/sql driver

```go
import (
    "database/sql"
    _ "bnema.dev/purego-sqlite/driver"
)

db, err := sql.Open("sqlite3", "./my.db")
```

`QueryContext`, `ExecContext`, `PrepareContext`, and `BeginTx` use direct
SQLite paths. Cancelling a context interrupts only its active operation; the
connection remains safe to reuse after rows are closed or exhausted.

### Direct API

`sqlite.Open` opens a database read-write, creating it if needed, and accepts
SQLite `file:` URIs such as `file:app.db?mode=ro` for read-only access.
`sqlite.OpenFlags(dsn, flags, vfs)` takes explicit `SQLITE_OPEN_*` flags and an
optional VFS name (`""` selects the default).

`sqlite.Open` returns a `*sqlite.Conn`. Its methods return concrete types:
`Prepare` returns `*sqlite.Stmt`, `Query` returns `*sqlite.Rows`, and `Exec`
returns `*sqlite.Result`.

`Stmt.Exec` and `Stmt.Query` require exactly `Stmt.NumInput()` arguments.
`Conn.Query` and `Conn.Exec` with arguments enforce the same count for the
prepared statement. Zero-argument `Conn.Exec` uses `sqlite3_exec` and can run
multi-statement scripts.

```go
import "bnema.dev/purego-sqlite/sqlite"

conn, err := sqlite.Open("./my.db")
if err != nil {
    return err
}
defer conn.Close()

rows, err := conn.Query("SELECT name FROM users WHERE id = ?", 42)
if err != nil {
    return err
}
defer rows.Close()
// Iterate with rows.Next and rows.Scan, then check rows.Err.
```

#### Errors and handle lifetime

Use `errors.Is` with SQLite sentinels. `sqlite.ErrConstraint` matches any
constraint failure; `sqlite.ErrConstraintUnique` matches only the extended
UNIQUE code. Use `errors.As` to inspect `*sqlite.Error` for the message and codes.

When an optional symbol is absent, generated wrappers with an `error` result
return an error matching `sqlite.ErrNotAvailable`. Wrappers without an `error`
result panic with that error. Package functions without an `error` result also
panic if the SQLite library fails to load or initialize its bindings.

On closed receivers, generated wrappers return `ErrMisuse` when they return an
error, and otherwise return zero values or do nothing. Direct statement and
connection execution methods also return `ErrMisuse` on closed receivers.
Close rows and statements before their connection, and close blobs and backups
before their connections. Do not use a connection or its handles concurrently;
`Conn.Interrupt` is the exception and may run from another goroutine.

#### Bind and step a statement

Bind indices start at 1; column indices start at 0. `Step` returns `true` when a
row is ready and `false, nil` when the statement is done. `Reset` prepares the
statement for reuse without changing its bindings; `ClearBindings` sets them all
to NULL. `Exec` and `Query` bind their own arguments instead.

```go
stmt, err := conn.Prepare("SELECT ?")
if err != nil {
    return err
}
defer stmt.Close()
if err := stmt.BindText(1, "hello"); err != nil {
    return err
}
if row, err := stmt.Step(); err != nil {
    return err
} else if row {
    var value string
    if err := stmt.Scan(&value); err != nil {
        return err
    }
    // value == "hello"
}
```

#### Incremental blob I/O

Given `files(id INTEGER PRIMARY KEY, data BLOB)` with a four-byte `zeroblob(4)`
at row 1, open the blob for writing and write at byte offset 0. Blob reads and
writes do not resize it.

```go
blob, err := conn.BlobOpen("main", "files", "data", 1, true)
if err != nil {
    return err
}
writeErr := blob.Write([]byte("data"), 0)
return errors.Join(writeErr, blob.Close())
```

#### Online backup

With separate open connections `src` and `dst`, copy all pages using `Step(-1)`.
Use a positive page count for batches and retry later on `ErrBusy` or
`ErrLocked`. Do not use the destination for other operations until the backup
closes.

```go
backup, err := dst.Backup("main", src, "main")
if err != nil {
    return err
}
for {
    done, err := backup.Step(-1)
    if errors.Is(err, sqlite.ErrBusy) || errors.Is(err, sqlite.ErrLocked) {
        time.Sleep(10 * time.Millisecond) // bound retries with a deadline in production
        continue
    }
    if err != nil || done {
        return errors.Join(err, backup.Close())
    }
}
```

### Callbacks

On a direct `*sqlite.Conn`, use `CreateFunction` and `CreateAggregate` to
register Go SQL functions, `CreateCollation` to customize text ordering, and
`ExecFunc` to visit rows from one or more SQL statements (return `true` to
abort). Function `Context` and `Value` handles are valid only during the
callback. Aggregates cannot be used as window functions. `ExecFunc` supplies
copied text, stops each value at its first NUL byte, and uses `nil` for SQL
NULL.

`BusyHandler`, `CommitHook`, `RollbackHook`, `UpdateHook`, `ProgressHandler`,
and `SetAuthorizer` install connection callbacks; do not use the same connection
from these hooks. Never close a connection from one of its callbacks.
`BusyTimeout` replaces a handler set with `BusyHandler`.
Collation comparators can run on SQLite sorter threads: make them safe for
concurrent calls and copy any input you retain. A comparator must not panic:
SQLite cannot fail a comparison, so a write may complete with an inconsistent
index; run `REINDEX` after fixing it.

Recovered panics are returned as `*sqlite.CallbackPanicError` by the call that
ran the callback, such as `Step`, `Exec`, `Prepare`, `Reset`, `Close`,
`Backup.Step` or the blob methods, alongside a SQLite error when one occurs. A
panic does not imply a rollback: update, rollback and busy callbacks cannot
veto the statement.

### Testing with mocks

Accept `sqliteiface.DB` when you need a mockable database dependency. Pass
`sqliteiface.Wrap(conn)` for a live `*sqlite.Conn`, or pass a generated mock
from `sqlite/mocks` in tests without loading `libsqlite3.so`.

**Step 1: Accept the interface in your code**

```go
package userrepo

import (
    "fmt"

    "bnema.dev/purego-sqlite/sqlite/sqliteiface"
)

type UserRepo struct {
    db sqliteiface.DB
}

func New(db sqliteiface.DB) *UserRepo {
    return &UserRepo{db: db}
}

func (r *UserRepo) GetName(id int) (name string, err error) {
    rows, err := r.db.Query("SELECT name FROM users WHERE id = ?", id)
    if err != nil {
        return "", err
    }
    defer func() {
        if closeErr := rows.Close(); err == nil && closeErr != nil {
            name, err = "", closeErr
        }
    }()
    if !rows.Next() {
        if err := rows.Err(); err != nil {
            return "", err
        }
        return "", fmt.Errorf("user %d not found", id)
    }
    if err := rows.Scan(&name); err != nil {
        return "", err
    }
    return name, nil
}
```

In production, construct the repository with `userrepo.New(sqliteiface.Wrap(conn))`.

**Step 2: Mock it in tests**

```go
package userrepo_test

import (
    "errors"
    "testing"

    "example.com/myapp/userrepo"
    "bnema.dev/purego-sqlite/sqlite/mocks"
    "github.com/stretchr/testify/mock"
    "github.com/stretchr/testify/require"
)

func TestGetName(t *testing.T) {
    t.Run("success", func(t *testing.T) { testGetName(t, nil) })
    t.Run("close failure", func(t *testing.T) { testGetName(t, errors.New("close failed")) })
}

func testGetName(t *testing.T, closeErr error) {
    mockDB := mocks.NewMockDB(t)
    mockRows := mocks.NewMockRows(t)

    // Set up the call chain
    mockDB.EXPECT().
        Query("SELECT name FROM users WHERE id = ?", []any{42}).
        Return(mockRows, nil)
    mockRows.EXPECT().Next().Return(true)
    mockRows.EXPECT().Scan(mock.Anything).RunAndReturn(func(dest ...any) error {
        *(dest[0].(*string)) = "Alice"
        return nil
    })
    mockRows.EXPECT().Close().Return(closeErr)

    // Test
    repo := userrepo.New(mockDB)
    name, err := repo.GetName(42)
    if closeErr != nil {
        require.ErrorIs(t, err, closeErr)
        require.Empty(t, name)
    } else {
        require.NoError(t, err)
        require.Equal(t, "Alice", name)
    }
}
```

**Available mocks** in `bnema.dev/purego-sqlite/sqlite/mocks`:

| Mock | Interface | Key methods |
|---|---|---|
| `MockDB` | `sqliteiface.DB` | `Prepare`, `Exec`, `Query`, `Interrupt`, `Close` |
| `MockStmt` | `sqliteiface.Stmt` | `Exec`, `Query`, `NumInput`, `Close` |
| `MockRows` | `sqliteiface.Rows` | `Next`, `Scan`, `Columns`, `ColumnDeclTypes`, `Err`, `Close` |
| `MockResult` | `sqliteiface.Result` | `LastInsertId`, `RowsAffected` |

All mocks support `.EXPECT()` for type-safe expectations and `.On()`/`.Return()` for classic testify style.

> **Note:** The driver registers as `sqlite3`, the same name as mattn/go-sqlite3.
> Do not import both in the same binary.

## Requirements

- Go 1.27+
- SQLite runtime library: `libsqlite3.so` or the common versioned SONAME `libsqlite3.so.0`
- Optional strict override path: `SQLITE_LIB_PATH=/custom/path/libsqlite3.so` (when set, no default names are tried)

## Building

```
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./...
```

Integration tests need `libsqlite3.so`:

```
go test -tags integration ./...
```

### Row decoding

The `database/sql` driver returns `time.Time` values only for result columns
whose SQLite declared type is `DATE`, `DATETIME`, or `TIMESTAMP`.
Date-shaped values in ordinary `TEXT` columns remain strings. Expressions and
columns without a declared type likewise remain their SQLite storage type.

## Regenerating bindings

```
go generate ./...
```

This uses `cmd/sqlitegen/sqlite3.h` and Mockery v3.9.2. To generate bindings
against a different header, pass it explicitly:

```
go run ./cmd/sqlitegen --header /path/sqlite3.h
```

When invoked directly without an override, `sqlitegen` uses the embedded header.

## Project layout

```
sqlite/              concrete SQLite API
  sqliteiface/       mockable interfaces and live connection adapter
  mocks/             generated mocks for sqliteiface
driver/              database/sql adapter
internal/
  capi/              generated purego bindings
  loader/            SQLite shared library loader
cmd/sqlitegen/       binding generator and vendored header
integration/         database/sql integration tests
```

## License

MIT
