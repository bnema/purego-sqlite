package main

import (
	_ "embed"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
	"bnema.dev/purego-sqlite/internal/bindgen/emit"
)

var parseConfig = cparse.Config{
	APIMacro:            "SQLITE_API",
	Markers:             map[string]string{"SQLITE_DEPRECATED": "deprecated", "SQLITE_EXPERIMENTAL": "experimental"},
	FunctionNamePattern: `sqlite3\w*`,
	DefineNamePattern:   `SQLITE_\w+|SQLITE3_TEXT`,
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
		"size_t":               "uintptr",
	},
	Initialisms: map[string]bool{
		"ID": true, "URL": true, "SQL": true, "DB": true, "VFS": true,
		"WAL": true, "API": true, "V2": true, "V3": true,
	},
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

var defineConfig = cmodel.DefineConfig{
	Prefix:     "SQLITE_",
	NameGroups: map[string]string{"SQLITE3_TEXT": "Text"},
	SingleTokenGroups: map[string]string{
		"OK": "Result", "ERROR": "Result", "INTERNAL": "Result", "PERM": "Result",
		"ABORT": "Result", "BUSY": "Result", "LOCKED": "Result", "NOMEM": "Result",
		"READONLY": "Result", "INTERRUPT": "Result", "IOERR": "Result", "CORRUPT": "Result",
		"NOTFOUND": "Result", "FULL": "Result", "CANTOPEN": "Result", "PROTOCOL": "Result",
		"EMPTY": "Result", "SCHEMA": "Result", "TOOBIG": "Result", "CONSTRAINT": "Result",
		"MISMATCH": "Result", "MISUSE": "Result", "NOLFS": "Result", "AUTH": "Result",
		"FORMAT": "Result", "RANGE": "Result", "NOTADB": "Result", "NOTICE": "Result",
		"WARNING": "Result", "ROW": "Result", "DONE": "Result",
	},
	SkipValue: func(val string) bool {
		// Skip C casts such as ((sqlite3_destructor_type)0).
		return strings.Contains(val, "sqlite3_") && strings.Contains(val, ")")
	},
}

//go:embed sqlite3.h
var defaultHeader []byte

const (
	headerEnv  = "SQLITE_HEADER"
	headerHelp = "path to sqlite3.h (defaults to " + headerEnv + " or the embedded header)"
)

var emitConfig = emit.Config{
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
