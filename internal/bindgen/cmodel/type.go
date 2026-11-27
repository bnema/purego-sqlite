package cmodel

// TypeKind classifies a C type without resolving typedef references.
type TypeKind string

const (
	TypeScalar  TypeKind = "scalar"
	TypePointer TypeKind = "pointer"
	TypeFuncPtr TypeKind = "funcptr"
	TypeNamed   TypeKind = "named"
	TypeVoid    TypeKind = "void"
)

// Type represents a C type. Const qualifies this level, not Elem.
type Type struct {
	Kind  TypeKind
	Name  string // builtin spelling or referenced C name
	Const bool
	Elem  *Type    // pointer target
	Sig   *FuncSig // function pointer signature
}

// FuncSig describes the signature of a function pointer.
type FuncSig struct {
	CallConv   string // calling convention macro spelling, if present
	ReturnType Type
	Params     []Param
	IsVariadic bool
}

// TypedefKind distinguishes aliases from function pointer declarations.
type TypedefKind string

const (
	TypedefAlias   TypedefKind = "alias"
	TypedefFuncPtr TypedefKind = "funcptr"
)

// Typedef is a simple C type alias or a function pointer declaration.
type Typedef struct {
	Name string
	Kind TypedefKind
	Type Type     // alias target
	Sig  *FuncSig // function pointer signature
}
