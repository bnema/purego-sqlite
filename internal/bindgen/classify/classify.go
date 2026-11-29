package classify

import (
	"fmt"
	"go/token"
	"maps"
	"path"
	"slices"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/naming"
)

// Status is the outcome of classifying one C function.
type Status uint8

const (
	Safe        Status = iota + 1 // every parameter and the return have a safe Go marshaling
	Raw                           // only the raw ABI binding is available
	Skipped                       // excluded by policy
	Unsupported                   // declaration could not be parsed
)

func (s Status) String() string {
	switch s {
	case Safe:
		return "safe"
	case Raw:
		return "raw"
	case Skipped:
		return "skipped"
	case Unsupported:
		return "unsupported"
	}
	return fmt.Sprintf("Status(%d)", uint8(s))
}

// MarshalKind describes how a C parameter or result crosses into Go.
type MarshalKind uint8

const (
	Receiver       MarshalKind = iota + 1 // first parameter, a configured handle
	Scalar                                // by-value number, or a Value integer return
	BoolInt                               // integer with 0/1 semantics
	ResultCode                            // integer result code (RC return)
	StrIn                                 // const char* converted from a Go string
	StrInNullable                         // const char* where nil is meaningful
	BytesIn                               // const void* plus length [plus destructor, passed as transient]
	SizedStringIn                         // const char* plus explicit byte length and optional transient destructor
	BytesOut                              // void* buffer plus length, filled by C
	OutScalar                             // non-const pointer to an integer, written by C
	OutHandle                             // T** for a configured handle, a constructor result
	ErrmsgOut                             // explicit char** error message, freed by the wrapper
	OwnedStrRet                           // char* return the wrapper must free
	BorrowedStrRet                        // char* or const char* return owned by C
	SizedStrRet                           // unsigned char* return copied using an Annotation.CopyReturn byte count
	SizedBytesRet                         // const void* return copied using an Annotation.CopyReturn byte count
)

var marshalNames = [...]string{"", "receiver", "scalar", "boolInt", "resultCode", "strIn", "strInNullable",
	"bytesIn", "sizedStringIn", "bytesOut", "outScalar", "outHandle", "errmsgOut", "ownedStrRet", "borrowedStrRet", "sizedStrRet", "sizedBytesRet"}

func (k MarshalKind) String() string {
	if int(k) < len(marshalNames) && k != 0 {
		return marshalNames[k]
	}
	return fmt.Sprintf("MarshalKind(%d)", uint8(k))
}

// ReturnIndex is the Marshal index of a function's return value.
const ReturnIndex = -1

// Marshal describes one claimed parameter group or the return value.
type Marshal struct {
	Kind   MarshalKind
	Index  int // zero-based C parameter index, or ReturnIndex
	CType  string
	Handle *Handle // Receiver and OutHandle
	Len    int     // length parameter index for sized inputs and outputs, else -1
	Dtor   int     // destructor parameter index for sized inputs, else -1
}

// Binding is the classification of one C function.
type Binding struct {
	Enum             map[int][]string
	EnumSince        map[string]int // minimum runtime version by enum constant
	ParamNames       map[int]string
	BoolParams       []int
	CopyReturn       string
	LengthFailure    string
	Doc              string
	UnrecordedErrors bool
	CheckedArgs      bool
	RunsCallbacks    bool
	Func             cmodel.Function
	Status           Status
	Reason           string
	Receiver         *Handle
	GoName           string    // method name on Receiver, or a package function name
	Params           []Marshal // claimed parameter groups in C order, including out parameters
	Results          []Marshal // out parameters in C order, then the return value unless void

	DoneCodes []string // result codes reported as success with completion
}

// Symbol returns the qualified Go symbol of a binding, such as "Conn.Close".
func (b Binding) Symbol() string {
	if b.Receiver == nil {
		return b.GoName
	}
	return b.Receiver.GoType + "." + b.GoName
}

// Classify assigns a binding status to every function. It returns an error
// when a safe binding would collide with hand-written code in Spec.TargetDir
// or with another binding.
func Classify(functions []cmodel.Function, defs cmodel.Typedefs, spec Spec) ([]Binding, error) {
	var methods map[string]map[string]bool
	if spec.TargetDir != "" {
		var err error
		if methods, err = HandWrittenMethods(spec.TargetDir); err != nil {
			return nil, err
		}
	}
	c := classifier{spec: spec, defs: defs, handles: make(map[string]*Handle, len(spec.Handles))}
	for i := range spec.Handles {
		c.handles[spec.Handles[i].CType] = &spec.Handles[i]
	}
	bindings := make([]Binding, 0, len(functions))
	symbols := make(map[string]string)
	for _, fn := range functions {
		ann := spec.Annotations[fn.CName]
		for _, rule := range spec.IntReturns {
			if matched, _ := path.Match(rule.Pattern, fn.CName); matched {
				if err := c.validateIntReturn(fn); err != nil {
					return nil, err
				}
			}
		}
		if len(ann.DoneCodes) > 0 {
			kind := ann.Return
			if kind == 0 {
				kind = c.intReturn(fn.CName)
			}
			if kind != RC {
				return nil, fmt.Errorf("%s: done codes require a result-code return", fn.CName)
			}
		}
		if ann.Return != 0 || len(ann.DoneCodes) > 0 || ann.UnrecordedErrors {
			if err := c.validateIntReturn(fn); err != nil {
				return nil, err
			}
		}
		if err := c.validateClaims(fn, spec.Annotations[fn.CName]); err != nil {
			return nil, err
		}
		b := c.classify(fn)
		if b.Status == Safe {
			if !token.IsIdentifier(b.GoName) || !token.IsExported(b.GoName) {
				return nil, fmt.Errorf("%s: invalid exported Go name %q", fn.CName, b.GoName)
			}
			recv := ""
			if b.Receiver != nil {
				recv = b.Receiver.GoType
			}
			if methods[recv][b.GoName] {
				return nil, fmt.Errorf("%s: %s collides with hand-written code in %s; annotate Rename, Skip or HandWritten", fn.CName, b.Symbol(), spec.TargetDir)
			}
			if prev, ok := symbols[b.Symbol()]; ok {
				return nil, fmt.Errorf("%s and %s both map to %s", prev, fn.CName, b.Symbol())
			}
			symbols[b.Symbol()] = fn.CName
		}
		bindings = append(bindings, b)
	}
	return bindings, nil
}

type classifier struct {
	spec    Spec
	defs    cmodel.Typedefs
	handles map[string]*Handle
}

func (c classifier) classify(fn cmodel.Function) Binding {
	b := Binding{Func: fn}
	ann := c.spec.Annotations[fn.CName]
	switch {
	case ann.Skip:
		return c.skipped(b, ann.Reason)
	case ann.HandWritten:
		return c.skipped(b, "hand-written")
	}
	for _, rule := range c.spec.Skips {
		if rule.matches(fn) {
			return c.skipped(b, rule.Reason)
		}
	}
	if fn.IsVariadic {
		return c.raw(b, "variadic")
	}

	start := 0
	if len(fn.Params) > 0 {
		if h := c.handlePtr(fn.Params[0].Type); h != nil {
			b.Receiver = h
			b.Params = append(b.Params, c.marshal(Receiver, 0, fn.Params[0].Type, h))
			start = 1
		}
	}
	for i := start; i < len(fn.Params); {
		m, n, reason := c.claimParam(fn, i, ann)
		if reason != "" {
			return c.raw(b, reason)
		}
		b.Params = append(b.Params, m)
		switch m.Kind {
		case OutScalar, OutHandle, ErrmsgOut:
			b.Results = append(b.Results, m)
		}
		i += n
	}
	ret, reason := c.claimReturn(fn, ann)
	if reason != "" {
		return c.raw(b, reason)
	}
	if len(ann.DoneCodes) > 0 {
		b.DoneCodes = ann.DoneCodes
	}
	b.ParamNames, b.BoolParams, b.Doc = ann.ParamNames, ann.BoolParams, ann.Doc
	b.CopyReturn, b.LengthFailure = ann.CopyReturn, ann.LengthFailure
	b.UnrecordedErrors = ann.UnrecordedErrors
	b.CheckedArgs = ann.CheckedArgs
	b.RunsCallbacks = ann.RunsCallbacks
	b.Enum, b.EnumSince = ann.Enum, ann.EnumSince
	if ret.Kind != 0 {
		b.Results = append(b.Results, ret)
	}
	b.Status = Safe
	b.GoName = c.goName(fn.CName, b.Receiver, ann)
	return b
}

func (c classifier) skipped(b Binding, reason string) Binding {
	b.Status, b.Reason, b.Params, b.Results, b.Receiver = Skipped, reason, nil, nil, nil
	return b
}

func (c classifier) raw(b Binding, reason string) Binding {
	b.Status, b.Reason, b.Params, b.Results, b.Receiver = Raw, reason, nil, nil, nil
	return b
}

func (c classifier) marshal(kind MarshalKind, index int, t cmodel.Type, h *Handle) Marshal {
	return Marshal{Kind: kind, Index: index, CType: cmodel.Spelling(t), Handle: h, Len: -1, Dtor: -1}
}

// validateClaims checks shapes without deriving ownership or argument relationships from them.
func (c classifier) validateClaims(fn cmodel.Function, ann Annotation) error {
	if ann.CopyReturn != "" {
		r, err := c.defs.Resolve(fn.ReturnType)
		if err != nil || ann.OwnedReturn != 0 || len(fn.Params) != 1 || c.handlePtr(fn.Params[0].Type) == nil || sizedReturnKind(r) == 0 {
			return fmt.Errorf("%s: incompatible sized buffer return", fn.CName)
		}
	}
	if ann.OwnedReturn != 0 {
		r, err := c.defs.Resolve(fn.ReturnType)
		if err != nil || !(ann.OwnedReturn == Free && isPointerTo(r, false, "char", false) || ann.OwnedReturn == Borrowed && (isPointerTo(r, false, "char", false) || isPointerTo(r, false, "char", true))) {
			return fmt.Errorf("%s: incompatible string return ownership", fn.CName)
		}
	}
	for _, i := range slices.Sorted(maps.Keys(ann.Params)) {
		claim := ann.Params[i]
		if i < 0 || i >= len(fn.Params) {
			return fmt.Errorf("%s: claim for unknown parameter %d", fn.CName, i)
		}
		t := fn.Params[i].Type
		ptr := t.Kind == cmodel.TypePointer && !t.Const && t.Elem != nil
		valid := false
		switch claim.Kind {
		case StrIn:
			valid = isPointerTo(t, false, "char", true)
		case BytesIn, BytesOut, SizedStringIn:
			pointerOK := isPointerTo(t, false, "void", claim.Kind == BytesIn)
			if claim.Kind == SizedStringIn {
				pointerOK = isPointerTo(t, false, "char", true)
			}
			valid = pointerOK && claim.Length == i+1 && i+1 < len(fn.Params) && c.isInteger(fn.Params[i+1].Type)
			if claim.Transient {
				valid = valid && claim.Kind != BytesOut && i+2 < len(fn.Params) && c.isDestructor(fn.Params[i+2].Type)
			}
			if _, exists := ann.Params[i+1]; exists {
				valid = false
			}
			if _, exists := ann.Params[i+2]; exists && claim.Transient {
				valid = false
			}
		case OutScalar:
			valid = ptr && !t.Elem.Const && c.isInteger(*t.Elem) && !c.isChar(*t.Elem)
		case OutHandle:
			valid = ptr && c.handlePtr(*t.Elem) != nil
		case ErrmsgOut:
			valid = ptr && isPointerTo(*t.Elem, false, "char", false)
		}
		if claim.Kind != BytesIn && claim.Kind != BytesOut && claim.Kind != SizedStringIn && (claim.Transient || claim.Length != 0) {
			valid = false
		}
		if !valid {
			return fmt.Errorf("%s: incompatible %s claim for parameter %d (%s)", fn.CName, claim.Kind, i, cmodel.Spelling(t))
		}
	}
	if !ann.HandWritten {
		for _, i := range ann.Nullable {
			if ann.Params[i].Kind != StrIn {
				return fmt.Errorf("%s: nullable parameter %d requires a string claim", fn.CName, i)
			}
		}
	}
	return nil
}

// claimParam claims the parameter group starting at i and returns its size.
func (c classifier) claimParam(fn cmodel.Function, i int, ann Annotation) (Marshal, int, string) {
	t := fn.Params[i].Type
	if claim, ok := ann.Params[i]; ok {
		m, n := c.marshal(claim.Kind, i, t, nil), 1
		switch claim.Kind {
		case StrIn:
			if slices.Contains(ann.Nullable, i) {
				m.Kind = StrInNullable
			}
		case BytesIn, BytesOut, SizedStringIn:
			m.Len, n = claim.Length, 2
			if claim.Transient {
				m.Dtor, n = i+2, 3
			}
		case OutHandle:
			m.Handle = c.handlePtr(*t.Elem)
		}
		return m, n, ""
	}
	if r, err := c.defs.Resolve(t); err == nil {
		switch r.Kind {
		case cmodel.TypeFuncPtr:
			return Marshal{}, 0, "callback"
		case cmodel.TypeScalar:
			return c.marshal(Scalar, i, t, nil), 1, ""
		}
	}
	return Marshal{}, 0, fmt.Sprintf("unclaimed-param:%d:%s", i, cmodel.Spelling(t))
}

func sizedReturnKind(t cmodel.Type) MarshalKind {
	switch {
	// const char* lowers to a Go string, which cannot carry an explicit length.
	case isPointerTo(t, false, "unsigned char", true):
		return SizedStrRet
	case isPointerTo(t, false, "void", true):
		return SizedBytesRet
	default:
		return 0
	}
}

func (c classifier) claimReturn(fn cmodel.Function, ann Annotation) (Marshal, string) {
	t := fn.ReturnType
	m := c.marshal(0, ReturnIndex, t, nil)
	r, err := c.defs.Resolve(t)
	if ann.CopyReturn != "" {
		m.Kind = sizedReturnKind(r)
		return m, ""
	}
	if ann.OwnedReturn != 0 {
		m.Kind = BorrowedStrRet
		if ann.OwnedReturn == Free {
			m.Kind = OwnedStrRet
		}
		return m, ""
	}
	if err != nil {
		return m, "unclaimed-return:" + cmodel.Spelling(t)
	}
	switch {
	case r.Kind == cmodel.TypeVoid:
		return Marshal{}, ""
	case r.Kind == cmodel.TypeScalar && r.Name == "int":
		kind := ann.Return
		if kind == 0 {
			kind = c.intReturn(fn.CName)
		}
		switch kind {
		case RC:
			m.Kind = ResultCode
		case Value:
			m.Kind = Scalar
		case Bool:
			m.Kind = BoolInt
		default:
			return m, "ambiguous-int-return"
		}
		return m, ""
	case r.Kind == cmodel.TypeScalar:
		m.Kind = Scalar
		return m, ""
	}
	return m, "unclaimed-return:" + cmodel.Spelling(t)
}

func (c classifier) intReturn(name string) IntReturnKind {
	for _, rule := range c.spec.IntReturns {
		if ok, _ := path.Match(rule.Pattern, name); ok {
			return rule.Kind
		}
	}
	return 0
}

// handlePtr returns the configured handle for a non-const T*.
func (c classifier) handlePtr(t cmodel.Type) *Handle {
	if t.Kind != cmodel.TypePointer || t.Const || t.Elem == nil || t.Elem.Const || t.Elem.Kind != cmodel.TypeNamed {
		return nil
	}
	return c.handles[t.Elem.Name]
}

// isInteger reports whether t resolves to a by-value integer type.
// Typedefs are followed only when they end in a scalar.
func (c classifier) isInteger(t cmodel.Type) bool {
	r, err := c.defs.Resolve(t)
	if err != nil || r.Kind != cmodel.TypeScalar {
		return false
	}
	return !strings.Contains(r.Name, "float") && !strings.Contains(r.Name, "double")
}

// isChar reports whether t resolves to a character type, whose pointers are text.
func (c classifier) isChar(t cmodel.Type) bool {
	r, err := c.defs.Resolve(t)
	return err != nil || strings.Contains(r.Name, "char")
}

// isDestructor reports whether t is a void (*)(void*) callback.
func (c classifier) isDestructor(t cmodel.Type) bool {
	r, err := c.defs.Resolve(t)
	if err != nil || r.Kind != cmodel.TypeFuncPtr || r.Sig == nil || r.Sig.IsVariadic || len(r.Sig.Params) != 1 {
		return false
	}
	ret, arg := r.Sig.ReturnType, r.Sig.Params[0].Type
	return ret.Kind == cmodel.TypeVoid && isPointerTo(arg, false, "void", false)
}

// isPointerTo matches a literal (not typedef'd) pointer to the builtin elem,
// so opaque pointer typedefs never marshal as strings or buffers.
func isPointerTo(t cmodel.Type, ptrConst bool, elem string, elemConst bool) bool {
	return t.Kind == cmodel.TypePointer && t.Const == ptrConst && t.Elem != nil &&
		t.Elem.Name == elem && t.Elem.Const == elemConst && t.Elem.Kind != cmodel.TypeNamed && t.Elem.Kind != cmodel.TypePointer
}

func (c classifier) goName(cname string, recv *Handle, ann Annotation) string {
	if ann.Rename != "" {
		return ann.Rename
	}
	prefixes := c.spec.StripPrefixes
	if recv != nil {
		prefixes = recv.StripPrefixes
	}
	for _, prefix := range prefixes {
		if rest, ok := strings.CutPrefix(cname, prefix); ok && rest != "" {
			cname = rest
			break
		}
	}
	return naming.Pascal(cname, c.spec.Initialisms)
}

func (c classifier) validateIntReturn(fn cmodel.Function) error {
	r, err := c.defs.Resolve(fn.ReturnType)
	if err != nil {
		return fmt.Errorf("%s: resolve integer return policy: %w", fn.CName, err)
	}
	if r.Kind != cmodel.TypeScalar || r.Name != "int" {
		return fmt.Errorf("%s: integer return policy requires C int, got %s", fn.CName, cmodel.Spelling(r))
	}
	return nil
}
