package main

import (
	_ "embed"
	"fmt"
	"regexp"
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
	if name == "SQLITE_RESULT_SUBTYPE" {
		return "Subtype"
	}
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
	ParamOverrides: map[string]map[int]emit.ParamOverride{
		"sqlite3_vsnprintf": {1: {From: "char*", To: "*byte"}},
		// Opaque callback registry IDs are passed to C as pointer-sized words.
		"sqlite3_exec":                {3: {From: "void*", To: "uintptr"}},
		"sqlite3_busy_handler":        {2: {From: "void*", To: "uintptr"}},
		"sqlite3_set_authorizer":      {2: {From: "void*", To: "uintptr"}},
		"sqlite3_progress_handler":    {3: {From: "void*", To: "uintptr"}},
		"sqlite3_create_function_v2":  {4: {From: "void*", To: "uintptr"}},
		"sqlite3_create_collation_v2": {3: {From: "void*", To: "uintptr"}},
		"sqlite3_commit_hook":         {2: {From: "void*", To: "uintptr"}},
		"sqlite3_rollback_hook":       {2: {From: "void*", To: "uintptr"}},
		"sqlite3_update_hook":         {2: {From: "void*", To: "uintptr"}},
	},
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
	ReturnOverrides: map[string]emit.ReturnOverride{
		// These return user data, which is a callback registry ID.
		"sqlite3_user_data":     {From: "void*", To: "uintptr"},
		"sqlite3_commit_hook":   {From: "void*", To: "uintptr"},
		"sqlite3_rollback_hook": {From: "void*", To: "uintptr"},
		"sqlite3_update_hook":   {From: "void*", To: "uintptr"},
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
const wrappedSymbols = "cmd/sqlitegen/wrapped_symbols.txt"

// targetDir holds the hand-written public API checked for name collisions.
const targetDir = "sqlite"

// Only statement counters need a version gate: sqlite3_stmt_status can
// index counters directly. DB status dispatches by switch (unsupported verbs
// fail), runtime status bounds-checks its index, and limit checks its ID.
var stmtstatusOps = []string{
	"SQLITE_STMTSTATUS_FULLSCAN_STEP",
	"SQLITE_STMTSTATUS_SORT",
	"SQLITE_STMTSTATUS_AUTOINDEX",
	"SQLITE_STMTSTATUS_VM_STEP",
	"SQLITE_STMTSTATUS_REPREPARE",
	"SQLITE_STMTSTATUS_RUN",
	"SQLITE_STMTSTATUS_FILTER_MISS",
	"SQLITE_STMTSTATUS_FILTER_HIT",
	"SQLITE_STMTSTATUS_MEMUSED",
}

// Minimum versions from the tagged SQLite src/sqlite.h.in releases.
// The first three counters are available on all supported runtimes.
var stmtstatusSince = map[string]int{
	"SQLITE_STMTSTATUS_VM_STEP":     3008000,
	"SQLITE_STMTSTATUS_REPREPARE":   3020000,
	"SQLITE_STMTSTATUS_RUN":         3020000,
	"SQLITE_STMTSTATUS_MEMUSED":     3020000,
	"SQLITE_STMTSTATUS_FILTER_MISS": 3038000,
	"SQLITE_STMTSTATUS_FILTER_HIT":  3038000,
}

var dbstatusOps = []string{
	"SQLITE_DBSTATUS_LOOKASIDE_USED",
	"SQLITE_DBSTATUS_CACHE_USED",
	"SQLITE_DBSTATUS_SCHEMA_USED",
	"SQLITE_DBSTATUS_STMT_USED",
	"SQLITE_DBSTATUS_LOOKASIDE_HIT",
	"SQLITE_DBSTATUS_LOOKASIDE_MISS_SIZE",
	"SQLITE_DBSTATUS_LOOKASIDE_MISS_FULL",
	"SQLITE_DBSTATUS_CACHE_HIT",
	"SQLITE_DBSTATUS_CACHE_MISS",
	"SQLITE_DBSTATUS_CACHE_WRITE",
	"SQLITE_DBSTATUS_DEFERRED_FKS",
	"SQLITE_DBSTATUS_CACHE_USED_SHARED",
	"SQLITE_DBSTATUS_CACHE_SPILL",
	"SQLITE_DBSTATUS_TEMPBUF_SPILL",
}
var statusOps = []string{
	"SQLITE_STATUS_MEMORY_USED",
	"SQLITE_STATUS_PAGECACHE_USED",
	"SQLITE_STATUS_PAGECACHE_OVERFLOW",
	"SQLITE_STATUS_SCRATCH_USED",
	"SQLITE_STATUS_SCRATCH_OVERFLOW",
	"SQLITE_STATUS_MALLOC_SIZE",
	"SQLITE_STATUS_PARSER_STACK",
	"SQLITE_STATUS_PAGECACHE_SIZE",
	"SQLITE_STATUS_SCRATCH_SIZE",
	"SQLITE_STATUS_MALLOC_COUNT",
}
var limitOps = []string{
	"SQLITE_LIMIT_LENGTH",
	"SQLITE_LIMIT_SQL_LENGTH",
	"SQLITE_LIMIT_COLUMN",
	"SQLITE_LIMIT_EXPR_DEPTH",
	"SQLITE_LIMIT_COMPOUND_SELECT",
	"SQLITE_LIMIT_VDBE_OP",
	"SQLITE_LIMIT_FUNCTION_ARG",
	"SQLITE_LIMIT_ATTACHED",
	"SQLITE_LIMIT_LIKE_PATTERN_LENGTH",
	"SQLITE_LIMIT_VARIABLE_NUMBER",
	"SQLITE_LIMIT_TRIGGER_DEPTH",
	"SQLITE_LIMIT_WORKER_THREADS",
	"SQLITE_LIMIT_PARSER_DEPTH",
	"SQLITE_LIMIT_SCHEMA",
	"SQLITE_LIMIT_TRIGGER_STEPS",
}

var classifySpec = classify.Spec{
	Handles: []classify.Handle{
		{CType: "sqlite3_context", GoType: "Context", StripPrefixes: []string{"sqlite3_"}},
		{CType: "sqlite3_value", GoType: "Value", StripPrefixes: []string{"sqlite3_value_"}},
		{CType: "sqlite3", GoType: "Conn", StripPrefixes: []string{"sqlite3_"}},
		{CType: "sqlite3_stmt", GoType: "Stmt", StripPrefixes: []string{"sqlite3_stmt_", "sqlite3_"}},
		// SQLite has no accessor for the connection of a blob or backup; the
		// Go wrapper keeps its parent Conn.
		{CType: "sqlite3_blob", GoType: "Blob", StripPrefixes: []string{"sqlite3_blob_", "sqlite3_"}},
		{CType: "sqlite3_backup", GoType: "Backup", StripPrefixes: []string{"sqlite3_backup_", "sqlite3_"}},
	},
	// Review every integer-returning wrapper explicitly.
	IntReturns: []classify.IntReturnRule{
		{Pattern: "sqlite3_backup_pagecount", Kind: classify.Value},
		{Pattern: "sqlite3_backup_remaining", Kind: classify.Value},
		{Pattern: "sqlite3_backup_step", Kind: classify.RC},
		{Pattern: "sqlite3_bind_blob", Kind: classify.RC},
		{Pattern: "sqlite3_bind_blob64", Kind: classify.RC},
		{Pattern: "sqlite3_bind_double", Kind: classify.RC},
		{Pattern: "sqlite3_bind_int", Kind: classify.RC},
		{Pattern: "sqlite3_bind_int64", Kind: classify.RC},
		{Pattern: "sqlite3_bind_null", Kind: classify.RC},
		{Pattern: "sqlite3_bind_parameter_index", Kind: classify.Value},
		{Pattern: "sqlite3_bind_text", Kind: classify.RC},
		{Pattern: "sqlite3_bind_zeroblob", Kind: classify.RC},
		{Pattern: "sqlite3_bind_zeroblob64", Kind: classify.RC},
		{Pattern: "sqlite3_blob_bytes", Kind: classify.Value},
		{Pattern: "sqlite3_blob_open", Kind: classify.RC},
		{Pattern: "sqlite3_blob_read", Kind: classify.RC},
		{Pattern: "sqlite3_blob_reopen", Kind: classify.RC},
		{Pattern: "sqlite3_blob_write", Kind: classify.RC},
		{Pattern: "sqlite3_busy_timeout", Kind: classify.RC},
		{Pattern: "sqlite3_changes", Kind: classify.Value},
		{Pattern: "sqlite3_column_count", Kind: classify.Value},
		{Pattern: "sqlite3_compileoption_used", Kind: classify.Bool},
		{Pattern: "sqlite3_data_count", Kind: classify.Value},
		{Pattern: "sqlite3_db_cacheflush", Kind: classify.RC},
		{Pattern: "sqlite3_db_readonly", Kind: classify.Value},
		{Pattern: "sqlite3_db_release_memory", Kind: classify.RC},
		{Pattern: "sqlite3_db_status", Kind: classify.RC},
		{Pattern: "sqlite3_db_status64", Kind: classify.RC},
		{Pattern: "sqlite3_errcode", Kind: classify.Value},
		{Pattern: "sqlite3_error_offset", Kind: classify.Value},
		{Pattern: "sqlite3_extended_errcode", Kind: classify.Value},
		{Pattern: "sqlite3_extended_result_codes", Kind: classify.RC},
		{Pattern: "sqlite3_get_autocommit", Kind: classify.Bool},
		{Pattern: "sqlite3_is_interrupted", Kind: classify.Bool},
		{Pattern: "sqlite3_keyword_count", Kind: classify.Value},
		{Pattern: "sqlite3_libversion_number", Kind: classify.Value},
		{Pattern: "sqlite3_limit", Kind: classify.Value},
		{Pattern: "sqlite3_load_extension", Kind: classify.RC},
		{Pattern: "sqlite3_status", Kind: classify.RC},
		{Pattern: "sqlite3_status64", Kind: classify.RC},
		{Pattern: "sqlite3_stmt_busy", Kind: classify.Bool},
		{Pattern: "sqlite3_stmt_isexplain", Kind: classify.Value},
		{Pattern: "sqlite3_stmt_readonly", Kind: classify.Bool},
		{Pattern: "sqlite3_stmt_status", Kind: classify.Value},
		{Pattern: "sqlite3_system_errno", Kind: classify.Value},
		{Pattern: "sqlite3_total_changes", Kind: classify.Value},
		{Pattern: "sqlite3_txn_state", Kind: classify.Value},
		{Pattern: "sqlite3_wal_autocheckpoint", Kind: classify.RC},
	},
	Annotations: map[string]classify.Annotation{
		"sqlite3_busy_timeout":         {HandWritten: true},
		"sqlite3_value_type":           {Return: classify.Value},
		"sqlite3_value_numeric_type":   {Return: classify.Value},
		"sqlite3_value_bytes":          {Return: classify.Value},
		"sqlite3_value_nochange":       {Return: classify.Bool, Rename: "NoChange"},
		"sqlite3_value_frombind":       {Return: classify.Bool, Rename: "FromBind"},
		"sqlite3_value_text":           {CopyReturn: "sqlite3_value_bytes", Doc: "It copies the UTF-8 text by byte length, preserving embedded NULs."},
		"sqlite3_value_blob":           {CopyReturn: "sqlite3_value_bytes", Doc: "It copies the blob. SQL NULL and zero-length blobs return nil."},
		"sqlite3_result_int64":         {ParamNames: map[int]string{1: "value"}},
		"sqlite3_result_double":        {ParamNames: map[int]string{1: "value"}},
		"sqlite3_result_text":          {LengthFailure: "sqlite3_result_error_toobig", ParamNames: map[int]string{1: "text"}, Params: map[int]classify.ParamClaim{1: {Kind: classify.SizedStringIn, Length: 2, Transient: true}}, Doc: "It copies UTF-8 text by byte length, preserving embedded NULs."},
		"sqlite3_result_blob":          {LengthFailure: "sqlite3_result_error_toobig", ParamNames: map[int]string{1: "data"}, Params: map[int]classify.ParamClaim{1: {Kind: classify.BytesIn, Length: 2, Transient: true}}},
		"sqlite3_result_error":         {LengthFailure: "sqlite3_result_error_toobig", ParamNames: map[int]string{1: "msg"}, Params: map[int]classify.ParamClaim{1: {Kind: classify.SizedStringIn, Length: 2}}},
		"sqlite3_result_error_code":    {ParamNames: map[int]string{1: "code"}},
		"sqlite3_result_zeroblob64":    {Return: classify.RC, UnrecordedErrors: true, Rename: "ResultZeroBlob64", ParamNames: map[int]string{1: "size"}},
		"sqlite3_result_error_nomem":   {Rename: "ResultErrorNoMem"},
		"sqlite3_result_error_toobig":  {Rename: "ResultErrorTooBig"},
		"sqlite3_bind_parameter_count": {Skip: true, Reason: "use Stmt.NumInput"},
		"sqlite3_activate_cerod":       {Skip: true, Reason: "SEE-only"},
		"sqlite3_preupdate_count":      {Skip: true, Reason: "only valid inside a preupdate callback (MR3c)"},

		// Connection methods.
		"sqlite3_extended_result_codes": {ParamNames: map[int]string{1: "on"}, BoolParams: []int{1}},
		"sqlite3_last_insert_rowid":     {Rename: "LastInsertRowID"},
		"sqlite3_set_last_insert_rowid": {Rename: "SetLastInsertRowID", ParamNames: map[int]string{1: "rowID"}},
		"sqlite3_errcode":               {Rename: "ErrCode"},
		"sqlite3_extended_errcode":      {Rename: "ExtendedErrCode"},
		"sqlite3_errmsg":                {Rename: "ErrMsg", OwnedReturn: classify.Borrowed},
		"sqlite3_get_autocommit":        {Rename: "Autocommit"},
		"sqlite3_limit":                 {Enum: map[int][]string{1: limitOps}, CheckedArgs: true, ParamNames: map[int]string{2: "newValue"}, Doc: "It returns the previous limit; a negative newValue leaves the limit unchanged."},
		"sqlite3_db_name":               {ParamNames: map[int]string{1: "index"}, OwnedReturn: classify.Borrowed},
		// The filename is a const char* typedef owned by the connection.
		"sqlite3_db_filename":    {OwnedReturn: classify.Borrowed, ParamNames: map[int]string{1: "schema"}, Params: map[int]classify.ParamClaim{1: {Kind: classify.StrIn}}},
		"sqlite3_db_readonly":    {Rename: "DBReadOnly", ParamNames: map[int]string{1: "schema"}, Doc: "It returns -1 for an unknown schema, 0 for read-write, or 1 for read-only.", Params: map[int]classify.ParamClaim{1: {Kind: classify.StrIn}}},
		"sqlite3_txn_state":      {Nullable: []int{1}, ParamNames: map[int]string{1: "schema"}, Params: map[int]classify.ParamClaim{1: {Kind: classify.StrIn}}},
		"sqlite3_load_extension": {UnrecordedErrors: true, RunsCallbacks: true, Nullable: []int{2}, ParamNames: map[int]string{1: "path", 2: "entryPoint"}, Params: map[int]classify.ParamClaim{1: {Kind: classify.StrIn}, 2: {Kind: classify.StrIn}, 3: {Kind: classify.ErrmsgOut}}},

		"sqlite3_blob_open":          {RunsCallbacks: true, ParamNames: map[int]string{1: "schema", 2: "table", 3: "column", 4: "rowID", 5: "writable"}, BoolParams: []int{5}, Params: map[int]classify.ParamClaim{1: {Kind: classify.StrIn}, 2: {Kind: classify.StrIn}, 3: {Kind: classify.StrIn}, 6: {Kind: classify.OutHandle}}},
		"sqlite3_db_status":          {Enum: map[int][]string{1: dbstatusOps}, UnrecordedErrors: true, ParamNames: map[int]string{2: "current", 3: "highwater", 4: "reset"}, BoolParams: []int{4}, Params: map[int]classify.ParamClaim{2: {Kind: classify.OutScalar}, 3: {Kind: classify.OutScalar}}},
		"sqlite3_db_status64":        {Enum: map[int][]string{1: dbstatusOps}, UnrecordedErrors: true, ParamNames: map[int]string{1: "op", 2: "current", 3: "highwater", 4: "reset"}, BoolParams: []int{4}, Params: map[int]classify.ParamClaim{2: {Kind: classify.OutScalar}, 3: {Kind: classify.OutScalar}}},
		"sqlite3_wal_autocheckpoint": {Rename: "WALAutoCheckpoint", ParamNames: map[int]string{1: "pages"}},

		"sqlite3_db_cacheflush": {Rename: "DBCacheFlush", UnrecordedErrors: true, RunsCallbacks: true},

		// Statement methods.
		"sqlite3_expanded_sql":          {OwnedReturn: classify.Free},
		"sqlite3_stmt_readonly":         {Rename: "ReadOnly"},
		"sqlite3_stmt_isexplain":        {Rename: "IsExplain", Doc: "It returns 0 for ordinary statements, 1 for EXPLAIN, or 2 for EXPLAIN QUERY PLAN."},
		"sqlite3_stmt_status":           {Enum: map[int][]string{1: stmtstatusOps}, EnumSince: stmtstatusSince, ParamNames: map[int]string{2: "reset"}, BoolParams: []int{2}},
		"sqlite3_stmt_scanstatus_reset": {Rename: "ScanStatusReset"},
		"sqlite3_bind_blob":             {ParamNames: map[int]string{1: "index", 2: "data"}, Params: map[int]classify.ParamClaim{2: {Kind: classify.BytesIn, Length: 3, Transient: true}}},
		"sqlite3_bind_blob64":           {ParamNames: map[int]string{1: "index", 2: "data"}, Params: map[int]classify.ParamClaim{2: {Kind: classify.BytesIn, Length: 3, Transient: true}}},
		"sqlite3_bind_double":           {ParamNames: map[int]string{1: "index", 2: "value"}},
		"sqlite3_bind_int":              {ParamNames: map[int]string{1: "index", 2: "value"}},
		"sqlite3_bind_int64":            {ParamNames: map[int]string{1: "index", 2: "value"}},
		"sqlite3_bind_null":             {ParamNames: map[int]string{1: "index"}},
		"sqlite3_bind_text":             {ParamNames: map[int]string{1: "index", 2: "text"}, Params: map[int]classify.ParamClaim{2: {Kind: classify.SizedStringIn, Length: 3, Transient: true}}, Doc: "It binds UTF-8 text by byte length, preserving embedded NULs."},
		"sqlite3_bind_text64":           {Skip: true, Reason: "use Stmt.BindText for UTF-8 text"},
		"sqlite3_bind_zeroblob":         {Rename: "BindZeroBlob", ParamNames: map[int]string{1: "index", 2: "size"}},
		"sqlite3_bind_zeroblob64":       {Rename: "BindZeroBlob64", ParamNames: map[int]string{1: "index", 2: "size"}},
		"sqlite3_bind_parameter_name":   {ParamNames: map[int]string{1: "index"}, OwnedReturn: classify.Borrowed},
		"sqlite3_bind_parameter_index":  {ParamNames: map[int]string{1: "name"}, Params: map[int]classify.ParamClaim{1: {Kind: classify.StrIn}}},
		"sqlite3_column_name":           {ParamNames: map[int]string{1: "col"}, OwnedReturn: classify.Borrowed},
		"sqlite3_column_database_name":  {ParamNames: map[int]string{1: "col"}, OwnedReturn: classify.Borrowed},
		"sqlite3_column_table_name":     {ParamNames: map[int]string{1: "col"}, OwnedReturn: classify.Borrowed},
		"sqlite3_column_origin_name":    {ParamNames: map[int]string{1: "col"}, OwnedReturn: classify.Borrowed},
		"sqlite3_column_decltype":       {Rename: "ColumnDeclType", ParamNames: map[int]string{1: "col"}, OwnedReturn: classify.Borrowed},

		// Package functions.
		"sqlite3_libversion":         {Rename: "LibVersion", OwnedReturn: classify.Borrowed},
		"sqlite3_libversion_number":  {Rename: "LibVersionNumber"},
		"sqlite3_sourceid":           {Rename: "SourceID", OwnedReturn: classify.Borrowed},
		"sqlite3_compileoption_used": {Rename: "CompileOptionUsed", ParamNames: map[int]string{0: "option"}, Params: map[int]classify.ParamClaim{0: {Kind: classify.StrIn}}},
		"sqlite3_compileoption_get":  {Rename: "CompileOptionGet", ParamNames: map[int]string{0: "index"}, OwnedReturn: classify.Borrowed},
		"sqlite3_incomplete":         {Doc: "It reports zero for complete SQL, SQLITE_EMPTY for whitespace or comments alone, or a nonzero value describing what is needed to complete the input.", Params: map[int]classify.ParamClaim{0: {Kind: classify.StrIn}}},
		"sqlite3_errstr":             {Rename: "ErrString", ParamNames: map[int]string{0: "code"}, OwnedReturn: classify.Borrowed},
		"sqlite3_memory_highwater":   {Rename: "MemoryHighWater", ParamNames: map[int]string{0: "reset"}, BoolParams: []int{0}},
		"sqlite3_soft_heap_limit64":  {ParamNames: map[int]string{0: "bytes"}},
		"sqlite3_hard_heap_limit64":  {ParamNames: map[int]string{0: "bytes"}},
		"sqlite3_status":             {Enum: map[int][]string{0: statusOps}, UnrecordedErrors: true, ParamNames: map[int]string{1: "current", 2: "highwater", 3: "reset"}, BoolParams: []int{3}, Params: map[int]classify.ParamClaim{1: {Kind: classify.OutScalar}, 2: {Kind: classify.OutScalar}}},
		"sqlite3_status64":           {Enum: map[int][]string{0: statusOps}, UnrecordedErrors: true, ParamNames: map[int]string{1: "current", 2: "highwater", 3: "reset"}, BoolParams: []int{3}, Params: map[int]classify.ParamClaim{1: {Kind: classify.OutScalar}, 2: {Kind: classify.OutScalar}}},

		// Blob and backup methods.
		"sqlite3_blob_reopen":      {RunsCallbacks: true, ParamNames: map[int]string{1: "rowID"}},
		"sqlite3_blob_read":        {RunsCallbacks: true, Doc: "It transfers the entire buffer at offset; it does not implement io.ReaderAt or io.WriterAt.", ParamNames: map[int]string{1: "buf", 3: "offset"}, Params: map[int]classify.ParamClaim{1: {Kind: classify.BytesOut, Length: 2}}},
		"sqlite3_blob_write":       {RunsCallbacks: true, Doc: "It transfers the entire buffer at offset; it does not implement io.ReaderAt or io.WriterAt.", ParamNames: map[int]string{1: "data", 3: "offset"}, Params: map[int]classify.ParamClaim{1: {Kind: classify.BytesIn, Length: 2}}},
		"sqlite3_backup_pagecount": {Rename: "PageCount"},
		"sqlite3_backup_step":      {DoneCodes: []string{"SQLITE_DONE"}, UnrecordedErrors: true, RunsCallbacks: true, ParamNames: map[int]string{1: "pages"}, Doc: "It returns done when the copy is complete; retry later on ErrBusy or ErrLocked."},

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
		"sqlite3_blob_close":            {HandWritten: true},
		"sqlite3_backup_init":           {HandWritten: true},
		"sqlite3_backup_finish":         {HandWritten: true},
		"sqlite3_column_blob":           {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_column_bytes":          {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_column_bytes16":        {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_column_double":         {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_column_int":            {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_column_int64":          {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_column_text":           {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_column_text16":         {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_column_type":           {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_column_value":          {Skip: true, Reason: "row accessor: use Rows.Scan"},
		"sqlite3_initialize":            {Skip: true, Reason: "process-global lifecycle"},
		"sqlite3_shutdown":              {Skip: true, Reason: "process-global lifecycle"},
		"sqlite3_os_init":               {Skip: true, Reason: "process-global lifecycle"},
		"sqlite3_os_end":                {Skip: true, Reason: "process-global lifecycle"},
		"sqlite3_reset_auto_extension":  {Skip: true, Reason: "process-global lifecycle"},
		"sqlite3_enable_load_extension": {Skip: true, Reason: "enables SQL load_extension(); use Conn.EnableLoadExtensionAPI"},
		"sqlite3_wal_checkpoint":        {Skip: true, Reason: "superseded by Conn.WALCheckpoint"},
		"sqlite3_complete":              {HandWritten: true},
		"sqlite3_wal_checkpoint_v2":     {HandWritten: true},
		// Callback registration owns Go state, so its wrappers are hand-written.
		"sqlite3_busy_handler":        {HandWritten: true},
		"sqlite3_commit_hook":         {HandWritten: true},
		"sqlite3_rollback_hook":       {HandWritten: true},
		"sqlite3_update_hook":         {HandWritten: true},
		"sqlite3_progress_handler":    {HandWritten: true},
		"sqlite3_set_authorizer":      {HandWritten: true},
		"sqlite3_create_function_v2":  {HandWritten: true},
		"sqlite3_create_collation_v2": {HandWritten: true},
		"sqlite3_normalized_sql":      {OwnedReturn: classify.Borrowed},
		"sqlite3_sql":                 {OwnedReturn: classify.Borrowed},
	},
	Skips: []classify.SkipRule{
		{Pattern: "sqlite3_create_function", Reason: "legacy registration without destructor"},
		{Pattern: "sqlite3_create_collation", Reason: "legacy registration without destructor"},
		{Pattern: "sqlite3_create_window_function", Reason: "window callbacks deferred"},
		{Pattern: "sqlite3_trace", Reason: "trace and profiling callbacks deferred"},
		{Pattern: "sqlite3_trace_v2", Reason: "trace and profiling callbacks deferred"},
		{Pattern: "sqlite3_profile", Reason: "trace and profiling callbacks deferred"},
		{Pattern: "sqlite3_wal_hook", Reason: "connection callbacks deferred"},
		{Pattern: "sqlite3_preupdate_hook", Reason: "connection callbacks deferred"},
		{Pattern: "sqlite3_autovacuum_pages", Reason: "connection callbacks deferred"},
		{Pattern: "sqlite3_unlock_notify", Reason: "connection callbacks deferred"},
		{Pattern: "sqlite3_collation_needed", Reason: "connection callbacks deferred"},
		{Pattern: "sqlite3_collation_needed16", Reason: "connection callbacks deferred"},
		{Pattern: "sqlite3_auto_extension", Reason: "process-global callbacks deferred"},
		{Pattern: "sqlite3_cancel_auto_extension", Reason: "process-global callbacks deferred"},
		{Pattern: "sqlite3_memory_alarm", Reason: "process-global callbacks deferred"},
		{Pattern: "sqlite3_create_module", Reason: "virtual table callbacks deferred"},
		{Pattern: "sqlite3_create_module_v2", Reason: "virtual table callbacks deferred"},
		{Pattern: "sqlite3_rtree_geometry_callback", Reason: "virtual table callbacks deferred"},
		{Pattern: "sqlite3_rtree_query_callback", Reason: "virtual table callbacks deferred"},
		{Pattern: "sqlite3_carray_bind", Reason: "array payload ownership deferred"},
		{Pattern: "sqlite3_carray_bind_v2", Reason: "array payload ownership deferred"},
		{Pattern: "sqlite3_set_auxdata", Reason: "auxiliary payload ownership deferred"},
		{Pattern: "sqlite3_set_clientdata", Reason: "auxiliary payload ownership deferred"},
		{Pattern: "sqlite3_bind_pointer", Reason: "auxiliary payload ownership deferred"},
		{Pattern: "sqlite3_result_pointer", Reason: "auxiliary payload ownership deferred"},
		{Pattern: "sqlite3_create_function16", Reason: "UTF-16 callbacks deferred"},
		{Pattern: "sqlite3_create_collation16", Reason: "UTF-16 callbacks deferred"},
		{Pattern: "sqlite3_bind_text16", Reason: "UTF-16 callbacks deferred"},
		{Pattern: "sqlite3_result_text16", Reason: "UTF-16 callbacks deferred"},
		{Pattern: "sqlite3_result_text16le", Reason: "UTF-16 callbacks deferred"},
		{Pattern: "sqlite3_result_text16be", Reason: "UTF-16 callbacks deferred"},
		{Pattern: "sqlite3_result_blob64", Reason: "result payload ownership deferred"},
		{Pattern: "sqlite3_result_text64", Reason: "result payload ownership deferred"},
		{Pattern: "sqlite3session_*_strm", Reason: "session streaming callbacks deferred"},
		{Pattern: "sqlite3session_table_filter", Reason: "session callbacks deferred"},
		{Pattern: "sqlite3changeset_apply*", Reason: "changeset callbacks deferred"},
		{Pattern: "sqlite3changeset_*_strm", Reason: "changeset streaming callbacks deferred"},
		{Pattern: "sqlite3changegroup_*_strm", Reason: "changegroup streaming callbacks deferred"},
		{Pattern: "sqlite3rebaser_rebase_strm", Reason: "rebaser streaming callbacks deferred"},
		{Pattern: "sqlite3_value_text16*", Reason: "UTF-16 value and result access is not exposed"},
		{Pattern: "sqlite3_value_bytes16", Reason: "UTF-16 value and result access is not exposed"},
		{Pattern: "sqlite3_result_error16", Reason: "UTF-16 value and result access is not exposed"},
		{Pattern: "sqlite3_value_pointer", Reason: "opaque pointer values are not exposed"},
		{Pattern: "sqlite3_value_subtype", Reason: "subtype metadata is not exposed"},
		{Pattern: "sqlite3_result_subtype", Reason: "subtype metadata is not exposed"},
		{Pattern: "sqlite3_value_dup", Reason: "retained value ownership is not exposed"},
		{Pattern: "sqlite3_value_free", Reason: "retained value ownership is not exposed"},
		{Pattern: "sqlite3_value_int", Reason: "use Value.Int64"},
		{Pattern: "sqlite3_result_int", Reason: "use Context.ResultInt64"},
		{Pattern: "sqlite3_result_zeroblob", Reason: "use Context.ResultZeroBlob64"},
		{Pattern: "sqlite3_value_encoding", Reason: "value encoding metadata is not exposed"},
		{Pattern: "sqlite3_result_value", Reason: "forwarding native values is not exposed"},
		{Pattern: "sqlite3_result_str", Reason: "native string builder ownership is not exposed"},
		{Pattern: "sqlite3_user_data", Reason: "callback dispatch is internal"},
		{Pattern: "sqlite3_aggregate_context", Reason: "aggregate state is managed in Go"},
		{Pattern: "sqlite3_context_db_handle", Reason: "native callback connection handle is not exposed"},
		{Pattern: "sqlite3_get_auxdata", Reason: "auxiliary callback data is not exposed"},
		{Pattern: "*16*", Reason: "utf16"},
		{Deprecated: true, Reason: "deprecated"},
		{Variadic: true, Reason: "variadic"},
	},
	Initialisms:   emitConfig.Initialisms,
	StripPrefixes: []string{"sqlite3_", "sqlite3"},
	TargetDir:     targetDir,
}

var extendedResult = regexp.MustCompile(`^\(\s*([A-Za-z_]\w*)\s*\|\s*\(\s*[0-9]+\s*<<\s*8\s*\)\s*\)$`)

func sqliteExtendedPrimary(expr string) string {
	if m := extendedResult.FindStringSubmatch(expr); m != nil {
		return m[1]
	}
	return ""
}

func sqliteSentinel(code, primary, message string) string {
	extended := ""
	if code != primary {
		extended = ", ExtendedCode: " + code
	}
	return fmt.Sprintf("&Error{Code: %s%s, Msg: %q}", primary, extended, message)
}

// reexport generates constants and error sentinels into the public package.
var reexport = emit.Reexport{
	PackageName:      "sqlite",
	SourceImportPath: "bnema.dev/purego-sqlite/internal/capi",
	ConstsPath:       "sqlite/consts_gen.go",
	ErrorsPath:       "sqlite/errors_gen.go",
	ConstCategories: []string{
		// Primary and extended result codes.
		"Result", "Abort", "Auth", "Busy", "Cantopen", "Constraint", "Corrupt", "Error",
		"Ioerr", "Locked", "Notice", "Ok", "Readonly", "Warning",
		// Column types (including BLOB), open/prepare flags, and wrapper operations.
		"Blob", "Float", "Integer", "Null", "Text", "Open", "Prepare", "Limit",
		"Status", "Dbstatus", "Stmtstatus", "Checkpoint", "Txn", "Dbconfig",
	},
	Errors: emit.ErrorSentinels{
		Category:        "Result",
		TrimPrefix:      "SQLITE_",
		NamePrefix:      "Err",
		ExtendedPrimary: sqliteExtendedPrimary,
		Initializer:     sqliteSentinel,
		// Success codes.
		Exclude: []string{"SQLITE_OK", "SQLITE_ROW", "SQLITE_DONE"},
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
		{GoType: "Context", Var: "c", Path: "sqlite/context_gen.go"},
		{GoType: "Value", Var: "v", Path: "sqlite/value_gen.go"},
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
		Version:      "runtimeVersion",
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
		Callback:     "withCallbackErr",
	},
}
