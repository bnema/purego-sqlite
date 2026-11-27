package model

// Header represents the parsed content of sqlite3.h.
type Header struct {
	Functions []Function
	Defines   []Define
}

// Function represents a parsed SQLITE_API function declaration.
type Function struct {
	CName        string // e.g. "sqlite3_open_v2"
	GoName       string // e.g. "Sqlite3OpenV2"
	ReturnCType  string // e.g. "int"
	ReturnGoType string // e.g. "int32"
	Params       []Param
	IsVariadic   bool
}

// Param represents a function parameter.
type Param struct {
	CName  string // e.g. "filename"
	GoName string // e.g. "filename"
	CType  string // e.g. "const char*"
	GoType string // e.g. "string"
}

// Define represents a #define constant.
type Define struct {
	CName string // e.g. "SQLITE_OK"
	Value string // e.g. "0"
}
