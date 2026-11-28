package sqlite

import (
	"fmt"

	"bnema.dev/purego-sqlite/internal/capi"
)

// validateRequiredSymbols checks the required bindings used by the hand-written API.
// Other SQLite entry points are optional and may be absent at runtime.
func validateRequiredSymbols() error {
	for _, symbol := range []struct {
		name    string
		missing bool
	}{
		{"sqlite3_open_v2", capi.Sqlite3OpenV2 == nil},
		{"sqlite3_backup_finish", capi.Sqlite3BackupFinish == nil},
		{"sqlite3_backup_init", capi.Sqlite3BackupInit == nil},
		{"sqlite3_blob_close", capi.Sqlite3BlobClose == nil},
		{"sqlite3_bind_blob", capi.Sqlite3BindBlob == nil},
		{"sqlite3_bind_double", capi.Sqlite3BindDouble == nil},
		{"sqlite3_bind_int64", capi.Sqlite3BindInt64 == nil},
		{"sqlite3_bind_null", capi.Sqlite3BindNull == nil},
		{"sqlite3_bind_parameter_count", capi.Sqlite3BindParameterCount == nil},
		{"sqlite3_bind_text", capi.Sqlite3BindText == nil},
		{"sqlite3_bind_zeroblob", capi.Sqlite3BindZeroblob == nil},
		{"sqlite3_changes", capi.Sqlite3Changes == nil},
		{"sqlite3_clear_bindings", capi.Sqlite3ClearBindings == nil},
		{"sqlite3_close_v2", capi.Sqlite3CloseV2 == nil},
		{"sqlite3_column_blob", capi.Sqlite3ColumnBlob == nil},
		{"sqlite3_column_bytes", capi.Sqlite3ColumnBytes == nil},
		{"sqlite3_column_count", capi.Sqlite3ColumnCount == nil},
		{"sqlite3_column_decltype", capi.Sqlite3ColumnDecltype == nil},
		{"sqlite3_column_double", capi.Sqlite3ColumnDouble == nil},
		{"sqlite3_column_int64", capi.Sqlite3ColumnInt64 == nil},
		{"sqlite3_column_name", capi.Sqlite3ColumnName == nil},
		{"sqlite3_column_text", capi.Sqlite3ColumnText == nil},
		{"sqlite3_column_type", capi.Sqlite3ColumnType == nil},
		{"sqlite3_errmsg", capi.Sqlite3Errmsg == nil},
		{"sqlite3_errstr", capi.Sqlite3Errstr == nil},
		{"sqlite3_exec", capi.Sqlite3Exec == nil},
		{"sqlite3_extended_errcode", capi.Sqlite3ExtendedErrcode == nil},
		{"sqlite3_finalize", capi.Sqlite3Finalize == nil},
		{"sqlite3_free", capi.Sqlite3Free == nil},
		{"sqlite3_interrupt", capi.Sqlite3Interrupt == nil},
		{"sqlite3_last_insert_rowid", capi.Sqlite3LastInsertRowid == nil},
		{"sqlite3_prepare_v2", capi.Sqlite3PrepareV2 == nil},
		{"sqlite3_reset", capi.Sqlite3Reset == nil},
		{"sqlite3_step", capi.Sqlite3Step == nil},
		{"sqlite3_stmt_readonly", capi.Sqlite3StmtReadonly == nil},
	} {
		if symbol.missing {
			return fmt.Errorf("sqlite: libsqlite3 lacks required symbol %s", symbol.name)
		}
	}
	return nil
}
