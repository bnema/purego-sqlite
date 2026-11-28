package classify

import (
	"fmt"
	"go/token"
	"path"
	"slices"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/naming"
)

// Status is the outcome of classifying one C function.
type Status uint8

const (
	Safe    Status = iota + 1 // every parameter and the return have a safe Go marshaling
	Raw                       // only the raw ABI binding is available
	Skipped                   // excluded by policy
)

func (s Status) String() string {
	switch s {
	case Safe:
		return "safe"
	case Raw:
		return "raw"
	case Skipped:
		return "skipped"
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
	BytesOut                              // void* buffer plus length, filled by C
	OutScalar                             // non-const pointer to an integer, written by C
	OutHandle                             // T** for a configured handle, a constructor result
	ErrmsgOut                             // char** named like an error message, freed by the wrapper
	OwnedStrRet                           // char* return the wrapper must free
	BorrowedStrRet                        // char* or const char* return owned by C
	HandleRet                             // T* return for a configured handle
)

var marshalNames = [...]string{"", "receiver", "scalar", "boolInt", "resultCode", "strIn", "strInNullable",
	"bytesIn", "bytesOut", "outScalar", "outHandle", "errmsgOut", "ownedStrRet", "borrowedStrRet", "handleRet"}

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
	Handle *Handle // Receiver, OutHandle and HandleRet
	Len    int     // length parameter index for BytesIn and BytesOut, else -1
	Dtor   int     // destructor parameter index for BytesIn, else -1
}

// Binding is the classification of one C function.
type Binding struct {
	ParamNames       map[int]string
	BoolParams       []int
	Doc              string
	UnrecordedErrors bool
	CheckedArgs      bool
	Func             cmodel.Function
	Status           Status
	Reason           string
	Receiver         *Handle
	GoName           string    // method name on Receiver, or a package function name
	Params           []Marshal // claimed parameter groups in C order, including out parameters
	Results          []Marshal // out parameters in C order, then the return value unless void
	ErrSource        ErrSource // where error details come from when the return is a status code
	DoneCodes        []string  // result codes reported as success with completion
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
	b := Binding{Func: fn, ErrSource: Static}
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
			b.Receiver, b.ErrSource = h, h.ErrSource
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
		if ret.Kind != ResultCode {
			return c.raw(b, "done-codes-without-result-code")
		}
		b.DoneCodes = ann.DoneCodes
	}
	b.ParamNames, b.BoolParams, b.Doc = ann.ParamNames, ann.BoolParams, ann.Doc
	b.UnrecordedErrors = ann.UnrecordedErrors
	b.CheckedArgs = ann.CheckedArgs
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

// claimParam claims the parameter group starting at i and returns its size.
func (c classifier) claimParam(fn cmodel.Function, i int, ann Annotation) (Marshal, int, string) {
	params := fn.Params
	t := params[i].Type
	next := func(k int) (cmodel.Type, bool) {
		if i+k < len(params) {
			return params[i+k].Type, true
		}
		return cmodel.Type{}, false
	}
	switch {
	case isPointerTo(t, false, "void", true): // const void*
		if l, ok := next(1); ok && c.isInteger(l) {
			m := c.marshal(BytesIn, i, t, nil)
			m.Len = i + 1
			if d, ok := next(2); ok && c.isDestructor(d) {
				m.Dtor = i + 2
				return m, 3, ""
			}
			return m, 2, ""
		}
	case isPointerTo(t, false, "void", false): // void*
		if l, ok := next(1); ok && c.isInteger(l) {
			m := c.marshal(BytesOut, i, t, nil)
			m.Len = i + 1
			return m, 2, ""
		}
	case isPointerTo(t, false, "char", true): // const char*
		kind := StrIn
		if slices.Contains(ann.Nullable, i) {
			kind = StrInNullable
		}
		return c.marshal(kind, i, t, nil), 1, ""
	case t.Kind == cmodel.TypePointer && !t.Const && t.Elem != nil && isPointerTo(*t.Elem, false, "char", false) && // char**
		strings.Contains(strings.ToLower(params[i].CName), "err"):
		return c.marshal(ErrmsgOut, i, t, nil), 1, ""
	case t.Kind == cmodel.TypePointer && !t.Const && t.Elem != nil && !t.Elem.Const && c.handlePtr(*t.Elem) != nil: // T**
		return c.marshal(OutHandle, i, t, c.handlePtr(*t.Elem)), 1, ""
	case t.Kind == cmodel.TypePointer && !t.Const && t.Elem != nil && !t.Elem.Const && c.isInteger(*t.Elem) && !c.isChar(*t.Elem): // int*
		return c.marshal(OutScalar, i, t, nil), 1, ""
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

func (c classifier) claimReturn(fn cmodel.Function, ann Annotation) (Marshal, string) {
	t := fn.ReturnType
	m := c.marshal(0, ReturnIndex, t, nil)
	if isPointerTo(t, false, "char", true) {
		m.Kind = BorrowedStrRet
		return m, ""
	}
	if isPointerTo(t, false, "char", false) {
		switch ann.OwnedReturn {
		case Free:
			m.Kind = OwnedStrRet
		case Borrowed:
			m.Kind = BorrowedStrRet
		default:
			return m, "ambiguous-ownership"
		}
		return m, ""
	}
	if h := c.handlePtr(t); h != nil {
		m.Kind, m.Handle = HandleRet, h
		return m, ""
	}
	r, err := c.defs.Resolve(t)
	// A typedef resolving to a C string is claimed only with explicit ownership.
	if err == nil && ann.OwnedReturn != 0 && (isPointerTo(r, false, "char", true) || isPointerTo(r, false, "char", false)) {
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
