package cmodel

// Header represents the parsed content of a C header.
type Header struct {
	Functions []Function
	Defines   []Define
	Typedefs  []Typedef // declarations in source order, including conditional alternatives
}

// Function represents a parsed C function declaration.
type Function struct {
	CName        string
	ReturnCType  string // diagnostic spelling
	ReturnType   Type
	Params       []Param
	IsVariadic   bool
	Deprecated   bool
	Experimental bool
}

// Param represents a function parameter.
type Param struct {
	CName   string
	CType   string // diagnostic spelling
	Type    Type
	Unnamed bool
}

// Define represents a #define constant.
type Define struct {
	CName string // e.g. "FOO_OK"
	Value string // e.g. "0"
}
