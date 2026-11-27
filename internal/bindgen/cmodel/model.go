package cmodel

// Header represents the parsed content of a C header.
type Header struct {
	Functions []Function
	Defines   []Define
	Typedefs  []Typedef // declarations in source order, including conditional alternatives
}

// Function represents a parsed C function declaration.
type Function struct {
	CName        string // e.g. "foo_open_v2"
	GoName       string // e.g. "FooOpenV2"
	ReturnCType  string // e.g. "int"
	ReturnGoType string // e.g. "int32"
	ReturnType   Type
	Params       []Param
	IsVariadic   bool
	Deprecated   bool
	Experimental bool
}

// Param represents a function parameter.
type Param struct {
	CName   string // e.g. "filename"
	GoName  string // e.g. "filename"
	CType   string // e.g. "const char*"
	GoType  string // e.g. "string"
	Type    Type
	Unnamed bool
}

// Define represents a #define constant.
type Define struct {
	CName string // e.g. "FOO_OK"
	Value string // e.g. "0"
}
