package main

import (
	_ "embed"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/classify"
	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
	"bnema.dev/purego-sqlite/internal/bindgen/emit"
)

var parseConfig = cparse.Config{
	APIMacro:            "SQLITE_API",
	CallConvMacros:      []string{"SQLITE_CALLBACK", "SQLITE_CDECL", "SQLITE_APICALL", "SQLITE_STDCALL"},
	Markers:             map[string]string{"SQLITE_DEPRECATED": "deprecated", "SQLITE_EXPERIMENTAL": "experimental"},
	FunctionNamePattern: `sqlite3\w*`,
	DefineNamePattern:   `SQLITE_\w+|SQLITE3_TEXT`,

	// Alternate scalar spellings in conditional typedef declarations.
	ScalarTypedefs: map[string]bool{"unsigned SQLITE_INT64_TYPE": true, "unsigned __int64": true},
}

var functionOverrides = []cmodel.Override{
	{Name: "sqlite3_config", Arities: []int{1, 2, 3}},
	{Name: "sqlite3_db_config", Arities: []int{2, 3, 4}},
	{Name: "sqlite3_snprintf", Arities: []int{3, 4, 5}},
	{Name: "sqlite3_test_control", Arities: []int{1, 2, 3}},
	{Name: "sqlite3_str_appendf", Arities: []int{2, 3, 4}},
	{Name: "sqlite3_log", Arities: []int{2, 3}},
	{Name: "sqlite3_vtab_config", Arities: []int{2, 3}},
}

var resultGroups = map[string]string{
	"OK": "Result", "ERROR": "Result", "INTERNAL": "Result", "PERM": "Result",
	"ABORT": "Result", "BUSY": "Result", "LOCKED": "Result", "NOMEM": "Result",
	"READONLY": "Result", "INTERRUPT": "Result", "IOERR": "Result", "CORRUPT": "Result",
	"NOTFOUND": "Result", "FULL": "Result", "CANTOPEN": "Result", "PROTOCOL": "Result",
	"EMPTY": "Result", "SCHEMA": "Result", "TOOBIG": "Result", "CONSTRAINT": "Result",
	"MISMATCH": "Result", "MISUSE": "Result", "NOLFS": "Result", "AUTH": "Result",
	"FORMAT": "Result", "RANGE": "Result", "NOTADB": "Result", "NOTICE": "Result",
	"WARNING": "Result", "ROW": "Result", "DONE": "Result",
}

func defineCategory(name string) string {
	if name == "SQLITE3_TEXT" {
		return "Text"
	}
	trimmed, ok := strings.CutPrefix(name, "SQLITE_")
	if !ok {
		return "Other"
	}
	first, _, suffix := strings.Cut(trimmed, "_")
	if !suffix && resultGroups[first] != "" {
		return resultGroups[first]
	}
	if first == "" {
		return "Other"
	}
	return first[:1] + strings.ToLower(first[1:])
}

var defineConfig = cmodel.DefineConfig{
	// Build configuration and calling convention macros are not API constants.
	SkipDefines: []string{"SQLITE_THREADSAFE", "SQLITE_WASI", "SQLITE_STDCALL"},
}

//go:embed sqlite3.h
var defaultHeader []byte

const (
	headerEnv  = "SQLITE_HEADER"
	headerHelp = "path to sqlite3.h (defaults to " + headerEnv + " or the embedded header)"
)

var emitConfig = emit.Config{
	MaxSyscallArgs: 15, // purego Linux ppc64le marshals only a1 through a15
	ParamOverrides: map[string]map[int]string{"sqlite3_vsnprintf": {1: "*byte"}},
	CTypes: map[string]string{
		"void":                 "",
		"int":                  "int32",
		"int*":                 "*int32",
		"unsigned int":         "uint32",
		"char*":                "string",
		"const char*":          "string",
		"unsigned char":        "uint8",
		"unsigned char*":       "*byte",
		"const unsigned char*": "*byte",
		"sqlite3_int64":        "int64",
		"sqlite_int64":         "int64",
		"sqlite3_int64*":       "*int64",
		"sqlite_int64*":        "*int64",
		"sqlite3_uint64":       "uint64",
		"sqlite_uint64":        "uint64",
		"double":               "float64",
		"char":                 "int8", // plain char is signed on the target Linux ABI
		"long":                 "int",
		"unsigned":             "uint32",
		"va_list":              "uintptr",
		"unsigned long":        "uint",    // LP64 Linux
		"sqlite3_filename":     "uintptr", // preserve the opaque filename address
		"size_t":               "uintptr",
	},
	Initialisms: map[string]bool{
		"ID": true, "URL": true, "SQL": true, "DB": true, "VFS": true,
		"WAL": true, "API": true, "V2": true, "V3": true,
	},
	ReturnTypes:    map[string]string{"char*": "*byte"},
	DefineCategory: defineCategory,
	TypedefChoice: map[string]string{
		"sqlite_int64":      "long long int",
		"sqlite_uint64":     "unsigned long long int",
		"sqlite3_rtree_dbl": "double",
	},
	PackageName:      "capi",
	GeneratorName:    "sqlitegen",
	PuregoImportPath: "bnema.dev/purego",
	RegisterComment:  "// Register loads all SQLite C API symbols from the shared library handle.",
	OptionalSymbolsComment: `// shared library, which is essential because optional SQLite APIs (e.g.
// sqlite3_normalized_sql, sqlite3_snapshot_*) vary across builds and versions.`,
	Overrides: functionOverrides,
	Defines:   defineConfig,
	Files: []emit.File{
		{Template: "functions.tmpl", Path: "internal/capi/functions_gen.go"},
		{Template: "enums.tmpl", Path: "internal/capi/enums_gen.go"},
		{Template: "variadic.tmpl", Path: "internal/capi/variadic_gen.go"},
		{Template: "register.tmpl", Path: "internal/capi/register_gen.go"},
	},
}

// coverageReport is the classification report path relative to the output root.
const coverageReport = "cmd/sqlitegen/coverage_gen.tsv"

// targetDir holds the hand-written public API checked for name collisions.
const targetDir = "sqlite"

var classifySpec = classify.Spec{
	Handles: []classify.Handle{
		{CType: "sqlite3", GoType: "Conn", StripPrefixes: []string{"sqlite3_"}, ErrSource: classify.Self, Dtor: "sqlite3_close_v2"},
		{CType: "sqlite3_stmt", GoType: "Stmt", StripPrefixes: []string{"sqlite3_stmt_", "sqlite3_"}, ErrSource: classify.Parent, ParentAccessor: "sqlite3_db_handle", Dtor: "sqlite3_finalize"},
		// SQLite has no accessor for the connection of a blob or backup; the
		// Go wrapper keeps its parent Conn.
		{CType: "sqlite3_blob", GoType: "Blob", StripPrefixes: []string{"sqlite3_blob_", "sqlite3_"}, ErrSource: classify.Parent, Dtor: "sqlite3_blob_close"},
		{CType: "sqlite3_backup", GoType: "Backup", StripPrefixes: []string{"sqlite3_backup_", "sqlite3_"}, ErrSource: classify.Parent, Dtor: "sqlite3_backup_finish"},
	},
	// First match wins: specific Value and Bool rules precede broad RC globs.
	IntReturns: []classify.IntReturnRule{
		{Pattern: "sqlite3_bind_parameter_*", Kind: classify.Value},
		{Pattern: "sqlite3_column_*", Kind: classify.Value},
		{Pattern: "sqlite3_*changes*", Kind: classify.Value},
		{Pattern: "sqlite3_*_count", Kind: classify.Value},
		{Pattern: "sqlite3_data_count", Kind: classify.Value},
		{Pattern: "sqlite3_limit", Kind: classify.Value}, // previous limit value
		{Pattern: "sqlite3_blob_bytes", Kind: classify.Value},
		{Pattern: "sqlite3_backup_remaining", Kind: classify.Value},
		{Pattern: "sqlite3_backup_pagecount", Kind: classify.Value},
		{Pattern: "sqlite3_errcode", Kind: classify.Value},
		{Pattern: "sqlite3_extended_errcode", Kind: classify.Value},
		{Pattern: "sqlite3_error_offset", Kind: classify.Value},
		{Pattern: "sqlite3_system_errno", Kind: classify.Value},
		{Pattern: "sqlite3_libversion_number", Kind: classify.Value},
		{Pattern: "sqlite3_txn_state", Kind: classify.Value},
		{Pattern: "sqlite3_stmt_isexplain", Kind: classify.Value}, // 0, 1 or 2
		{Pattern: "sqlite3_db_readonly", Kind: classify.Value},    // -1 for an unknown schema
		{Pattern: "sqlite3_stmt_status", Kind: classify.Value},
		{Pattern: "sqlite3_get_autocommit", Kind: classify.Bool},
		{Pattern: "sqlite3_stmt_readonly", Kind: classify.Bool},
		{Pattern: "sqlite3_stmt_busy", Kind: classify.Bool},
		{Pattern: "sqlite3_is_interrupted", Kind: classify.Bool},
		{Pattern: "sqlite3_compileoption_used", Kind: classify.Bool},
		{Pattern: "sqlite3_complete", Kind: classify.Bool},
		{Pattern: "sqlite3_bind_*", Kind: classify.RC},
		{Pattern: "sqlite3_open*", Kind: classify.RC},
		{Pattern: "sqlite3_prepare*", Kind: classify.RC},
		{Pattern: "sqlite3_close*", Kind: classify.RC},
		{Pattern: "sqlite3_exec", Kind: classify.RC},
		{Pattern: "sqlite3_reset", Kind: classify.RC},
		{Pattern: "sqlite3_finalize", Kind: classify.RC},
		{Pattern: "sqlite3_clear_bindings", Kind: classify.RC},
		{Pattern: "sqlite3_busy_timeout", Kind: classify.RC},
		{Pattern: "sqlite3_extended_result_codes", Kind: classify.RC},
		{Pattern: "sqlite3_blob_open", Kind: classify.RC},
		{Pattern: "sqlite3_blob_reopen", Kind: classify.RC},
		{Pattern: "sqlite3_blob_read", Kind: classify.RC},
		{Pattern: "sqlite3_blob_write", Kind: classify.RC},
		{Pattern: "sqlite3_blob_close", Kind: classify.RC},
		{Pattern: "sqlite3_backup_step", Kind: classify.RC},
		{Pattern: "sqlite3_backup_finish", Kind: classify.RC},
		{Pattern: "sqlite3_wal_checkpoint*", Kind: classify.RC},
		{Pattern: "sqlite3_wal_autocheckpoint", Kind: classify.RC},
		{Pattern: "sqlite3_db_cacheflush", Kind: classify.RC},
		{Pattern: "sqlite3_db_release_memory", Kind: classify.RC},
		{Pattern: "sqlite3_db_status*", Kind: classify.RC},
		{Pattern: "sqlite3_status*", Kind: classify.RC},
		{Pattern: "sqlite3_table_column_metadata", Kind: classify.RC},
		{Pattern: "sqlite3_enable_load_extension", Kind: classify.RC},
		{Pattern: "sqlite3_load_extension", Kind: classify.RC},
		{Pattern: "sqlite3_initialize", Kind: classify.RC},
		{Pattern: "sqlite3_shutdown", Kind: classify.RC},
	},
	Annotations: map[string]classify.Annotation{
		"sqlite3_expanded_sql":   {OwnedReturn: classify.Free},
		"sqlite3_txn_state":      {Nullable: []int{1}}, // NULL selects every schema
		"sqlite3_load_extension": {Nullable: []int{2}}, // NULL selects the default entry point
		// sqlite3_filename is a const char* typedef owned by the connection.
		"sqlite3_db_filename": {OwnedReturn: classify.Borrowed},
		// Step returns SQLITE_ROW or SQLITE_DONE on success.
		"sqlite3_step": {HandWritten: true},
		// Implemented by the hand-written Conn, Stmt and Rows API.
		"sqlite3_open":           {HandWritten: true},
		"sqlite3_open_v2":        {HandWritten: true, Nullable: []int{3}}, // NULL selects the default VFS
		"sqlite3_close":          {HandWritten: true},
		"sqlite3_close_v2":       {HandWritten: true},
		"sqlite3_prepare":        {HandWritten: true},
		"sqlite3_prepare_v2":     {HandWritten: true},
		"sqlite3_prepare_v3":     {HandWritten: true},
		"sqlite3_exec":           {HandWritten: true},
		"sqlite3_finalize":       {HandWritten: true},
		"sqlite3_reset":          {HandWritten: true},
		"sqlite3_clear_bindings": {HandWritten: true},
		"sqlite3_interrupt":      {HandWritten: true},
		// Stmt.Conn returns the owning *Conn; a second wrapper would break ownership.
		"sqlite3_db_handle": {HandWritten: true},
		// Blob.Close and Backup.Close are idempotent; Conn.Backup takes two connections.
		"sqlite3_blob_close":    {HandWritten: true},
		"sqlite3_backup_init":   {HandWritten: true},
		"sqlite3_backup_finish": {HandWritten: true},
		// Step returns SQLITE_DONE once every page is copied.
		"sqlite3_backup_step":   {DoneCodes: []string{"SQLITE_DONE"}, UnrecordedErrors: true},
		"sqlite3_db_status":     {UnrecordedErrors: true},
		"sqlite3_db_status64":   {UnrecordedErrors: true},
		"sqlite3_status":        {UnrecordedErrors: true},
		"sqlite3_status64":      {UnrecordedErrors: true},
		"sqlite3_db_cacheflush": {UnrecordedErrors: true},
		"sqlite3_limit":         {CheckedArgs: true},
	},
	Skips: []classify.SkipRule{
		{Pattern: "*16*", Reason: "utf16"},
		{Deprecated: true, Reason: "deprecated"},
		{Variadic: true, Reason: "variadic"},
	},
	Initialisms:   emitConfig.Initialisms,
	StripPrefixes: []string{"sqlite3_", "sqlite3"},
	TargetDir:     targetDir,
}

// reexport generates constants and error sentinels into the public package.
var reexport = emit.Reexport{
	PackageName:      "sqlite",
	SourceImportPath: "bnema.dev/purego-sqlite/internal/capi",
	ConstsPath:       "sqlite/consts_gen.go",
	ErrorsPath:       "sqlite/errors_gen.go",
	Errors: emit.ErrorSentinels{
		Category:   "Result",
		TrimPrefix: "SQLITE_",
		NamePrefix: "Err",
		TypeName:   "Error",
		// Success codes and the SQLITE_RESULT_SUBTYPE function flag.
		Exclude: []string{"SQLITE_OK", "SQLITE_ROW", "SQLITE_DONE", "SQLITE_RESULT_SUBTYPE"},
		// sqlite3_errstr text for each primary code; the integration tests
		// compare them with the loaded library.
		Messages: map[string]string{
			"SQLITE_ERROR":      "SQL logic error",
			"SQLITE_INTERNAL":   "unknown error",
			"SQLITE_PERM":       "access permission denied",
			"SQLITE_ABORT":      "query aborted",
			"SQLITE_BUSY":       "database is locked",
			"SQLITE_LOCKED":     "database table is locked",
			"SQLITE_NOMEM":      "out of memory",
			"SQLITE_READONLY":   "attempt to write a readonly database",
			"SQLITE_INTERRUPT":  "interrupted",
			"SQLITE_IOERR":      "disk I/O error",
			"SQLITE_CORRUPT":    "database disk image is malformed",
			"SQLITE_NOTFOUND":   "unknown operation",
			"SQLITE_FULL":       "database or disk is full",
			"SQLITE_CANTOPEN":   "unable to open database file",
			"SQLITE_PROTOCOL":   "locking protocol",
			"SQLITE_EMPTY":      "unknown error",
			"SQLITE_SCHEMA":     "database schema has changed",
			"SQLITE_TOOBIG":     "string or blob too big",
			"SQLITE_CONSTRAINT": "constraint failed",
			"SQLITE_MISMATCH":   "datatype mismatch",
			"SQLITE_MISUSE":     "bad parameter or other API misuse",
			"SQLITE_NOLFS":      "unknown error",
			"SQLITE_AUTH":       "authorization denied",
			"SQLITE_FORMAT":     "unknown error",
			"SQLITE_RANGE":      "column index out of range",
			"SQLITE_NOTADB":     "file is not a database",
			"SQLITE_NOTICE":     "notification message",
			"SQLITE_WARNING":    "warning message",
		},
		Renames: map[string]string{
			"SQLITE_NOMEM":                 "ErrNoMem",
			"SQLITE_CONSTRAINT_FOREIGNKEY": "ErrConstraintForeignKey",
			"SQLITE_CONSTRAINT_PRIMARYKEY": "ErrConstraintPrimaryKey",
			"SQLITE_CONSTRAINT_NOTNULL":    "ErrConstraintNotNull",
		},
	},
}

// wrappers generates safe Go wrappers for classified bindings.
var wrappers = emit.Wrappers{
	PackageName:    "sqlite",
	CAPIImportPath: "bnema.dev/purego-sqlite/internal/capi",
	FuncsPath:      "sqlite/funcs_gen.go",
	Receivers: []emit.WrapperReceiver{
		{GoType: "Conn", Var: "db", Path: "sqlite/conn_gen.go"},
		{GoType: "Stmt", Var: "s", Path: "sqlite/stmt_gen.go"},
		// Blobs report errors on, and must not outlive, their connection.
		{GoType: "Blob", Var: "b", Path: "sqlite/blob_gen.go", Construct: "&Blob{ptr: %[1]s, db: %[2]s}", Dtor: "Sqlite3BlobClose"},
		{GoType: "Backup", Var: "bk", Path: "sqlite/backup_gen.go"},
	},
	PublicTypes: map[string]string{
		"int":                    "int",
		"long long int":          "int64",
		"unsigned long long int": "uint64",
		"double":                 "float64",
	},
	SuccessCode: "SQLITE_OK",
	Helpers: emit.WrapperHelpers{
		Handle:       "handle",
		LastError:    "lastError",
		StaticError:  "staticError",
		Load:         "loadLibrary",
		NotAvailable: "notAvailable",
		Int32:        "int32Arg",
		Clamp:        "clampInt32",
		RangeError:   "argRangeError",
		BufferError:  "bufferTooBig",
		Nullable:     "nullableCString",
		PtrString:    "goString",
		AddrString:   "goStringAddr",
		OwnedString:  "ownedString",
		Errmsg:       "withErrmsg",
		Transient:    "transientDestructor",
		BytesPtr:     "bytesPtr",
		Uint64:       "uint64Arg",
	},
}
