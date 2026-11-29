package emit

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"bnema.dev/purego-sqlite/internal/bindgen/classify"
	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/naming"
)

// Wrappers configures safe Go wrappers generated from classified bindings
// into a hand-written public package. Unsupported marshaling plans are
// reported as pending rather than emitted.
type Wrappers struct {
	PackageName    string
	CAPIImportPath string // package declaring the raw function variables
	FuncsPath      string // output for bindings without a receiver
	Receivers      []WrapperReceiver
	PublicTypes    map[string]string // resolved C spelling to public Go type
	SuccessCode    string            // raw constant compared with result codes
	Helpers        WrapperHelpers
}

// WrapperReceiver maps a classify.Handle Go type to its output file.
type WrapperReceiver struct {
	GoType string
	Var    string // receiver variable name
	Path   string
	// Construct is a Go expression format building a value of GoType from
	// %[1]s, the new raw handle, and %[2]s, the receiver of the constructing
	// method (empty without one). Constructors returning this handle are
	// emitted only when Construct is set.
	Construct string
	Dtor      string // raw function variable releasing a handle after a failed constructor

}

// WrapperHelpers names hand-written helpers called by generated code.
type WrapperHelpers struct {
	Handle       string // method (h unsafe.Pointer, err error) on each receiver
	LastError    string // method (rc int32) error on each receiver
	StaticError  string // func (rc int32) error independent of a receiver
	Load         string // func() error loading the library
	NotAvailable string // func(symbol string) error for absent optional symbols
	Int32        string // func(int) (int32, bool) range-checked conversion for error results
	Clamp        string // func(int) int32 saturating conversion for value results
	Version      string // func() int returning the cached runtime version
	RangeError   string // func(name string) error
	BufferError  string // func() error for a buffer too large for the length argument
	Nullable     string // func(string) *byte: nil for "", else a NUL-terminated copy
	PtrString    string // func(*byte) string copying a borrowed C string; nil gives ""
	AddrString   string // func(uintptr) string copying a borrowed C string; 0 gives ""
	OwnedString  string // func(*byte) string copying then freeing a C string; nil gives ""
	Errmsg       string // func(err error, msg *byte) error: frees msg and, if err is set, uses msg as its message
	Transient    string // uintptr destructor constant telling C to copy input bytes
	BytesPtr     string // func([]byte) unsafe.Pointer: nil for a nil slice, a static byte for an empty one
	Uint64       string // func(int) (uint64, bool) range-checked conversion
	Callback     string // method (err error) error on each receiver adding errors raised by callbacks during the call
}

// Reserved local names in generated bodies; cArg<N> locals are reserved per call.
var wrapperLocals = []string{"cHandle", "cErr", "cRC", "cRet", "cLen", "cOK", "err", "done"}

type wrapperParam struct{ Name, Type string }

// wrapperConv declares Local before the call. Checked conversions return
// RangeError for Name when Expr reports failure through cOK.
type wrapperConv struct {
	Local, Name, Expr string
	Failure           string // helper called on a range failure
	FailureCName      string
	Checked           bool
	Buffer            bool
	Bool              bool
}

type wrapperOut struct {
	Name, Type, Expr string
}

type wrapperMethod struct {
	CName, GoName, CVar string
	Recv                *WrapperReceiver
	Notes               []string
	callPlan
}

// callPlan contains the lowered arguments, conversions, call and result policy.
type enumCheck struct {
	Name  string
	Cases []string
	Gated []enumGate
}

type enumGate struct {
	Name  string
	Since int
}

type callPlan struct {
	Enums       []enumCheck
	Params      []wrapperParam
	Convs       []wrapperConv
	Locals      []wrapperParam // zero-valued locals passed by pointer
	KeepAlive   []string
	Errmsg      string // *byte local receiving an error message
	CopyLength  string // qualified byte-count accessor for a copied return
	CopyLengthC string // C name of CopyLength
	Call        string // qualified raw call expression
	Outs        []wrapperOut
	Result      string // public result type of the return value, empty for void or error
	IsError     bool
	IsRC        bool
	Zero        string // value returned for a closed receiver
	Return      string // expression of cRet returned for value results
	ErrFunc     string // error builder for result codes
	Callback    string // qualified callback error helper wrapping every returned error, empty if none
	Done        []string
	Ctor        *wrapperCtor
}

// wrapperCtor returns a constructed handle from a T** out parameter.
type wrapperCtor struct {
	Local, Type, Construct, Dtor, CType, CDtor string
}

// Signature returns the Go result list. Results are named only when out
// parameters or a done flag need documenting names.
func (m wrapperMethod) Signature() string {
	type result struct{ name, typ string }
	var rs []result
	if m.Ctor != nil {
		rs = append(rs, result{"", "*" + m.Ctor.Type})
	}
	if len(m.Done) > 0 {
		rs = append(rs, result{"done", "bool"})
	}
	for _, o := range m.Outs {
		rs = append(rs, result{o.Name, o.Type})
	}
	if m.Result != "" {
		rs = append(rs, result{"", m.Result})
	}
	if m.IsError {
		rs = append(rs, result{"err", "error"})
	}
	named := len(m.Outs) > 0 || len(m.Done) > 0
	parts := make([]string, len(rs))
	for i, r := range rs {
		switch {
		case !named:
			parts[i] = r.typ
		case r.name == "":
			parts[i] = fmt.Sprintf("r%d %s", i, r.typ)
		default:
			parts[i] = r.name + " " + r.typ
		}
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		if !named {
			return " " + parts[0]
		}
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

// ZeroReturn lists the zero values for an early return with err.
func (m wrapperMethod) ZeroReturn(err string) string {
	var parts []string
	if m.Ctor != nil {
		parts = append(parts, "nil")
	}
	if len(m.Done) > 0 {
		parts = append(parts, "false")
	}
	for _, o := range m.Outs {
		parts = append(parts, zeroValue(o.Type))
	}
	if m.Result != "" {
		parts = append(parts, m.Zero)
	}
	if m.IsError {
		parts = append(parts, err)
	}
	return strings.Join(parts, ", ")
}

// CallbackErr wraps the error expression err with the callback error helper
// when the call can run user callbacks.
func (m wrapperMethod) CallbackErr(err string) string {
	if m.Callback == "" {
		return err
	}
	return m.Callback + "(" + err + ")"
}

// OutReturn lists done (when non-empty), the out values, then err.
func (m wrapperMethod) OutReturn(done, err string) string {
	var parts []string
	if done != "" {
		parts = append(parts, done)
	}
	for _, o := range m.Outs {
		parts = append(parts, o.Expr)
	}
	return strings.Join(append(parts, err), ", ")
}

func zeroValue(goType string) string {
	switch {
	case goType == "bool":
		return "false"
	case goType == "string":
		return `""`
	case strings.HasPrefix(goType, "*"), strings.HasPrefix(goType, "[]"):
		return "nil"
	}
	return "0"
}

type wrapperFile struct {
	GeneratorName, PackageName, CAPIImportPath, CAPI, SuccessCode string
	Helpers                                                       WrapperHelpers
	Methods                                                       []wrapperMethod
	Runtime, Unsafe                                               bool
}

// GenerateWrappers renders one file per receiver plus FuncsPath. It returns
// the reason each safe binding was not emitted, keyed by C name.
func GenerateWrappers(root string, hdr *cmodel.Header, cfg Config, bindings []classify.Binding, w Wrappers, logf func(string, ...any)) (map[string]string, error) {
	plan, err := PlanRaw(hdr, cfg, logf)
	if err != nil {
		return nil, err
	}
	outputs := Outputs{}
	pending, err := plan.RenderWrappers(outputs, bindings, w, logf)
	if err != nil {
		return nil, err
	}
	return pending, outputs.Write(root, logf)
}

func (p *RawPlan) RenderWrappers(outputs Outputs, bindings []classify.Binding, w Wrappers, logf func(string, ...any)) (map[string]string, error) {
	cfg, defs := p.data.Config, p.defs
	if logf == nil {
		logf = func(string, ...any) {}
	}
	capi := w.CAPIImportPath[strings.LastIndex(w.CAPIImportPath, "/")+1:]
	if !token.IsIdentifier(capi) {
		return nil, fmt.Errorf("raw import path %q does not end in an identifier", w.CAPIImportPath)
	}
	files := map[string]*wrapperFile{}
	paths := []string{w.FuncsPath}
	newFile := func() *wrapperFile {
		return &wrapperFile{GeneratorName: cfg.GeneratorName, PackageName: w.PackageName,
			CAPIImportPath: w.CAPIImportPath, CAPI: capi, SuccessCode: w.SuccessCode, Helpers: w.Helpers}
	}
	files[""] = newFile()
	receivers := map[string]*WrapperReceiver{}
	for i := range w.Receivers {
		r := &w.Receivers[i]
		if !token.IsIdentifier(r.Var) || r.Var == "_" || reservedWrapperNames(capi, w.Helpers)[r.Var] || strings.HasPrefix(r.Var, "cArg") {
			return nil, fmt.Errorf("%s: invalid or reserved receiver variable %q", r.GoType, r.Var)
		}
		receivers[r.GoType] = r
		files[r.GoType] = newFile()
		paths = append(paths, r.Path)
	}
	for _, p := range paths {
		if !filepath.IsLocal(p) {
			return nil, fmt.Errorf("non-local output path %q", p)
		}
	}

	pending := map[string]string{}
	for _, b := range bindings {
		if b.Status != classify.Safe {
			continue
		}
		raw, ok := p.functions[b.Func.CName]
		if !ok {
			return nil, fmt.Errorf("%s: public wrapper has no lowered raw symbol", b.Func.CName)
		}
		for _, i := range slices.Sorted(maps.Keys(b.Enum)) {
			seen := map[string]bool{}
			for _, name := range b.Enum[i] {
				v := p.constants[name]
				if i < 0 || i >= len(raw.Params) || !fitsResultCode(v, raw.Params[i].GoType) || seen[v.ExactString()] {
					return nil, fmt.Errorf("%s: invalid or duplicate enum constant %s", b.Func.CName, name)
				}
				seen[v.ExactString()] = true
			}
		}
		if err := p.validateDoneCodes(b, w.SuccessCode, raw.ReturnGoType); err != nil {
			return nil, err
		}
		m, reason, err := lowerWrapper(b, raw, p.functions, defs, w, receivers, capi)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			pending[b.Func.CName] = reason
			continue
		}
		if m.Ctor != nil {
			found := false
			for _, f := range p.functions {
				if f.GoName == m.Ctor.Dtor && len(f.Params) == 1 && f.Params[0].GoType == "unsafe.Pointer" && f.Params[0].CType == m.Ctor.CType && (f.ReturnGoType == "int32" || f.ReturnGoType == "") {
					m.Ctor.CDtor = f.CName
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("%s: missing or incompatible cleanup symbol %s", b.Func.CName, m.Ctor.Dtor)
			}
		}
		key := ""
		if m.Recv != nil {
			key = m.Recv.GoType
		}
		f := files[key]
		f.Methods = append(f.Methods, m)
		f.Runtime = f.Runtime || len(m.KeepAlive) > 0
		f.Unsafe = f.Unsafe || m.Errmsg != "" || m.Ctor != nil || strings.Contains(m.Call, "unsafe.") || m.CopyLength != ""
	}
	write := func(key, path string) error {
		out, err := emitTemplate("wrappers.tmpl", files[key])
		if err != nil {
			return fmt.Errorf("emit %s: %w", path, err)
		}
		return outputs.Add(path, out)
	}
	if err := write("", w.FuncsPath); err != nil {
		return nil, err
	}
	for _, r := range w.Receivers {
		if err := write(r.GoType, r.Path); err != nil {
			return nil, err
		}
	}
	logf("wrappers: %d emitted, %d pending", countMethods(files), len(pending))
	return pending, nil
}

func (p *RawPlan) validateDoneCodes(b classify.Binding, success, goType string) error {
	if len(b.Results) == 0 || b.Results[len(b.Results)-1].Kind != classify.ResultCode {
		return nil
	}
	value := p.constants[success]
	if !fitsResultCode(value, goType) {
		return fmt.Errorf("%s: invalid success constant %s", b.Func.CName, success)
	}
	seen := map[string]bool{value.ExactString(): true}
	for _, code := range b.DoneCodes {
		v := p.constants[code]
		if !fitsResultCode(v, goType) || seen[v.ExactString()] {
			return fmt.Errorf("%s: invalid or duplicate done constant %s", b.Func.CName, code)
		}
		seen[v.ExactString()] = true
	}
	return nil
}

func fitsResultCode(v constant.Value, typ string) bool {
	if v == nil || v.Kind() != constant.Int {
		return false
	}
	switch typ {
	case "int8", "int16", "int32", "int64", "uint8", "uint16", "uint32", "uint64":
		if bits, ok := strings.CutPrefix(typ, "uint"); ok {
			n, _ := strconv.Atoi(bits)
			_, err := strconv.ParseUint(v.ExactString(), 10, n)
			return err == nil
		}
		n, _ := strconv.Atoi(strings.TrimPrefix(typ, "int"))
		_, err := strconv.ParseInt(v.ExactString(), 10, n)
		return err == nil
	case "int", "uint", "uintptr": // portable across both 32- and 64-bit targets
		if typ == "int" {
			return fitsResultCode(v, "int32")
		}
		return fitsResultCode(v, "uint32")
	default:
		return false
	}
}

func reservedWrapperNames(capi string, helpers WrapperHelpers) map[string]bool {
	reserved := map[string]bool{capi: true, "runtime": true, "unsafe": true}
	for _, name := range types.Universe.Names() {
		reserved[name] = true
	}
	h := helpers
	for _, name := range []string{h.StaticError, h.Load, h.NotAvailable, h.Int32, h.Clamp, h.RangeError, h.Version, h.BufferError, h.Nullable, h.PtrString, h.AddrString, h.OwnedString, h.Errmsg, h.Transient, h.BytesPtr, h.Uint64} {
		reserved[name] = true
	}
	for _, l := range wrapperLocals {
		reserved[l] = true
	}
	return reserved
}

func countMethods(files map[string]*wrapperFile) int {
	n := 0
	for _, f := range files {
		n += len(f.Methods)
	}
	return n
}

func lowerWrapper(b classify.Binding, raw loweredFunction, inventory map[string]loweredFunction, defs cmodel.Typedefs, w Wrappers, receivers map[string]*WrapperReceiver, capi string) (wrapperMethod, string, error) {
	fn := b.Func
	m := wrapperMethod{CName: fn.CName, GoName: b.GoName, callPlan: callPlan{IsError: b.CheckedArgs || len(b.Enum) > 0}}
	if b.Doc != "" {
		m.Notes = append(m.Notes, b.Doc)
	}
	if b.Receiver != nil {
		if m.Recv = receivers[b.Receiver.GoType]; m.Recv == nil {
			return m, "pending-receiver:" + b.Receiver.GoType, nil
		}
	}
	marshals := make(map[int]classify.Marshal, len(b.Params))
	claimed := make(map[int]bool) // length and destructor parameters of byte groups
	for _, p := range b.Params {
		switch p.Kind {
		case classify.Receiver, classify.Scalar, classify.StrIn, classify.StrInNullable, classify.ErrmsgOut,
			classify.BytesIn, classify.BytesOut, classify.SizedStringIn, classify.OutScalar, classify.OutHandle:
		default:
			return m, "pending-marshal:" + p.Kind.String(), nil
		}
		marshals[p.Index] = p
		if p.Len >= 0 {
			claimed[p.Len] = true
		}
		if p.Dtor >= 0 {
			claimed[p.Dtor] = true
		}
	}
	var ret *classify.Marshal
	if n := len(b.Results); n > 0 && b.Results[n-1].Index == classify.ReturnIndex {
		ret = &b.Results[n-1]
		switch ret.Kind {
		case classify.Scalar, classify.BoolInt, classify.ResultCode, classify.BorrowedStrRet, classify.OwnedStrRet, classify.SizedStrRet, classify.SizedBytesRet:
		default:
			return m, "pending-marshal:" + ret.Kind.String(), nil
		}
	}
	isRC := ret != nil && ret.Kind == classify.ResultCode
	m.IsRC = isRC
	lookupHelper := func(name, result string) (string, error) {
		helper, ok := inventory[name]
		if !ok || m.Recv == nil || len(helper.Params) != 1 || helper.Params[0].GoType != "unsafe.Pointer" ||
			helper.Params[0].CType != raw.Params[0].CType || helper.ReturnGoType != result {
			return "", fmt.Errorf("%s: missing or incompatible buffer helper %s", fn.CName, name)
		}
		return capi + "." + helper.GoName, nil
	}
	var lengthFailure, lengthFailureC string
	if b.LengthFailure != "" {
		if ret != nil || m.IsError {
			return m, "", fmt.Errorf("%s: length failure helper requires a void wrapper", fn.CName)
		}
		helper, err := lookupHelper(b.LengthFailure, "")
		if err != nil {
			return m, "", err
		}
		lengthFailure, lengthFailureC = helper, b.LengthFailure
	}
	m.CVar = raw.GoName
	public := func(t cmodel.Type, where string) (string, bool, error) {
		r, err := defs.Resolve(t)
		if err != nil {
			return "", false, fmt.Errorf("%s %s: resolve %s: %w", fn.CName, where, cmodel.Spelling(t), err)
		}
		v, ok := w.PublicTypes[cmodel.Spelling(r)]
		return v, ok, nil
	}
	reserved := reservedWrapperNames(capi, w.Helpers)
	if m.Recv != nil {
		reserved[m.Recv.Var] = true
	}
	for i := range raw.Params {
		reserved[fmt.Sprintf("cArg%d", i)] = true
	}
	conversion := func(public, rawType string) string {
		return fmt.Sprintf("pending-conversion:%s->%s", public, rawType)
	}
	named := map[int]bool{}
	paramName := func(i int) (string, error) {
		name := raw.Params[i].GoName // synthetic for unnamed and keyword parameters
		if c := fn.Params[i].CName; c != "" {
			if camel := naming.LowerCamel(c); token.IsIdentifier(camel) && !goKeywords[camel] {
				name = camel
			}
		}
		if override, ok := b.ParamNames[i]; ok {
			name = override
			named[i] = true
		}
		base := name
		for suffix := 1; reserved[name]; suffix++ {
			name = fmt.Sprintf("%s%d", base, suffix)
		}
		reserved[name] = true
		return name, nil
	}
	// lengthArg converts len(name) to the raw type of length parameter li.
	lengthArg := func(li int, name string) (string, string) {
		local := fmt.Sprintf("cArg%d", li)
		switch raw.Params[li].GoType {
		case "int32":
			m.Convs = append(m.Convs, wrapperConv{Local: local, Name: name, Expr: fmt.Sprintf("%s(len(%s))", w.Helpers.Int32, name), Checked: true, Buffer: w.Helpers.BufferError != "", Failure: lengthFailure, FailureCName: lengthFailureC})
		case "uint64":
			m.Convs = append(m.Convs, wrapperConv{Local: local, Name: name, Expr: fmt.Sprintf("%s(len(%s))", w.Helpers.Uint64, name), Checked: true, Failure: lengthFailure, FailureCName: lengthFailureC})
		default:
			return "", conversion("length", raw.Params[li].GoType)
		}
		return local, ""
	}
	args := make([]string, len(raw.Params))
	for i, p := range raw.Params {
		if claimed[i] {
			continue // filled by its byte group
		}
		marshal, local := marshals[i], fmt.Sprintf("cArg%d", i)
		switch marshal.Kind {
		case classify.Receiver:
			args[i] = "cHandle"
			continue
		case classify.ErrmsgOut:
			if p.GoType != "unsafe.Pointer" || m.Errmsg != "" {
				return m, conversion("errmsg", p.GoType), nil
			}
			m.Errmsg = local
			args[i] = "unsafe.Pointer(&" + local + ")"
			continue
		case classify.OutHandle:
			r := receivers[marshal.Handle.GoType]
			if r == nil || r.Construct == "" || !isRC || m.Ctor != nil || p.GoType != "unsafe.Pointer" {
				return m, "pending-marshal:outHandle", nil
			}
			m.Ctor = &wrapperCtor{Local: local, Type: r.GoType, Dtor: r.Dtor, CType: marshal.Handle.CType + "*"}
			recv := ""
			if m.Recv != nil {
				recv = m.Recv.Var
			}
			m.Ctor.Construct = fmt.Sprintf(r.Construct, local, recv)
			args[i] = "unsafe.Pointer(&" + local + ")"
			continue
		case classify.OutScalar:
			elem, ok := strings.CutPrefix(p.GoType, "*")
			if !ok || !isRC {
				return m, "pending-marshal:outScalar", nil
			}
			typ, ok, err := public(*fn.Params[i].Type.Elem, fmt.Sprintf("out parameter %d", i))
			if err != nil {
				return m, "", err
			}
			if !ok {
				return m, "pending-type:" + cmodel.Spelling(fn.Params[i].Type), nil
			}
			name, err := paramName(i)
			if err != nil {
				return m, "", err
			}
			reserved[name] = false // a result, not a parameter
			m.Locals = append(m.Locals, wrapperParam{Name: local, Type: elem})
			// Drop the C pointer prefix: pCurrent -> current, pnLog -> nLog.
			out := wrapperOut{Name: name, Type: typ, Expr: local}
			if rest, ok := strings.CutPrefix(name, "p"); !named[i] && ok && rest != "" && (unicode.IsUpper(rune(rest[0])) || strings.HasPrefix(rest, "n") && len(rest) > 1 && unicode.IsUpper(rune(rest[1]))) {
				if short := naming.LowerFirst(rest); token.IsIdentifier(short) && !goKeywords[short] && !reserved[short] {
					out.Name = short
				}
			}
			reserved[out.Name] = true
			if typ != elem {
				out.Expr = typ + "(" + local + ")"
			}
			m.Outs = append(m.Outs, out)
			args[i] = "&" + local
			continue
		}
		name, err := paramName(i)
		if err != nil {
			return m, "", err
		}
		switch marshal.Kind {
		case classify.StrIn:
			if p.GoType != "string" {
				return m, conversion("string", p.GoType), nil
			}
			m.Params = append(m.Params, wrapperParam{Name: name, Type: "string"})
			args[i] = name
			continue
		case classify.StrInNullable:
			if p.GoType != "*byte" {
				return m, conversion("nullable string", p.GoType), nil
			}
			m.Params = append(m.Params, wrapperParam{Name: name, Type: "string"})
			m.Notes = append(m.Notes, fmt.Sprintf("An empty %s passes NULL.", name))
			m.Convs = append(m.Convs, wrapperConv{Local: local, Expr: fmt.Sprintf("%s(%s)", w.Helpers.Nullable, name)})
			m.KeepAlive = append(m.KeepAlive, local)
			args[i] = local
			continue
		case classify.BytesIn, classify.BytesOut, classify.SizedStringIn:
			if !isRC && lengthFailure == "" {
				return m, "pending-marshal:" + marshal.Kind.String(), nil
			}
			if marshal.Kind == classify.SizedStringIn {
				if p.GoType != "string" {
					return m, conversion("sized string", p.GoType), nil
				}
				// The raw string ABI passes a pointer to the full string, including embedded NULs.
				m.Params = append(m.Params, wrapperParam{Name: name, Type: "string"})
				args[i] = name
			} else {
				if p.GoType != "unsafe.Pointer" {
					return m, conversion("buffer", p.GoType), nil
				}
				m.Params = append(m.Params, wrapperParam{Name: name, Type: "[]byte"})
				if marshal.Kind == classify.BytesIn {
					m.Notes = append(m.Notes, fmt.Sprintf("A nil %s passes NULL; an empty non-nil %s passes an empty buffer.", name, name))
				}
				m.Convs = append(m.Convs, wrapperConv{Local: local, Expr: fmt.Sprintf("%s(%s)", w.Helpers.BytesPtr, name)})
				m.KeepAlive = append(m.KeepAlive, name)
				args[i] = local
			}
			n, reason := lengthArg(marshal.Len, name)
			if reason != "" {
				return m, reason, nil
			}
			args[marshal.Len] = n
			if marshal.Dtor >= 0 {
				if raw.Params[marshal.Dtor].GoType != "uintptr" {
					return m, conversion("destructor", raw.Params[marshal.Dtor].GoType), nil
				}
				args[marshal.Dtor] = w.Helpers.Transient
			}
			continue
		}
		if slices.Contains(b.BoolParams, i) {
			if marshal.Kind != classify.Scalar || p.GoType != "int32" {
				return m, "", fmt.Errorf("%s: boolean parameter %d does not lower to int32", fn.CName, i)
			}
			m.Params = append(m.Params, wrapperParam{Name: name, Type: "bool"})
			m.Convs = append(m.Convs, wrapperConv{Local: local, Name: name, Bool: true})
			args[i] = local
			continue
		}
		typ, ok, err := public(fn.Params[i].Type, fmt.Sprintf("parameter %d", i))
		if err != nil {
			return m, "", err
		}
		if !ok {
			return m, "pending-type:" + cmodel.Spelling(fn.Params[i].Type), nil
		}
		if cases := b.Enum[i]; len(cases) > 0 {
			if typ != "int" || p.GoType != "int32" {
				return m, "", fmt.Errorf("%s: incompatible enum %s", fn.CName, name)
			}
			check := enumCheck{Name: name}
			for _, code := range cases {
				if since := b.EnumSince[code]; since > 0 {
					if w.Helpers.Version == "" {
						return m, "", fmt.Errorf("%s: enum version gate needs a runtime version helper", fn.CName)
					}
					check.Gated = append(check.Gated, enumGate{Name: code, Since: since})
					m.Notes = append(m.Notes, fmt.Sprintf("%s requires runtime version %d; older libraries return ErrNotAvailable.", code, since))
				} else {
					check.Cases = append(check.Cases, code)
				}
			}
			m.Enums = append(m.Enums, check)
		}
		m.Params = append(m.Params, wrapperParam{Name: name, Type: typ})
		switch {
		case typ == p.GoType:
			args[i] = name
		case typ == "int" && p.GoType == "int32":
			conv := wrapperConv{Local: local, Name: name, Expr: fmt.Sprintf("%s(%s)", w.Helpers.Clamp, name)}
			if isRC || b.CheckedArgs || len(b.Enum) > 0 {
				conv.Expr, conv.Checked = fmt.Sprintf("%s(%s)", w.Helpers.Int32, name), true
			}
			m.Convs = append(m.Convs, conv)
			args[i] = local
		default:
			return m, conversion(typ, p.GoType), nil
		}
	}
	for _, i := range slices.Sorted(maps.Keys(b.ParamNames)) {
		if !named[i] {
			return m, "", fmt.Errorf("%s: annotated parameter name for index %d is unused", fn.CName, i)
		}
	}
	for _, i := range slices.Sorted(maps.Keys(b.Enum)) {
		if marshals[i].Kind != classify.Scalar || claimed[i] {
			return m, "", fmt.Errorf("%s: annotated enum parameter %d is unused", fn.CName, i)
		}
	}
	for _, i := range b.BoolParams {
		if marshals[i].Kind != classify.Scalar || claimed[i] {
			return m, "", fmt.Errorf("%s: annotated boolean parameter %d is unused", fn.CName, i)
		}
	}
	for i, arg := range args {
		if arg == "" {
			return m, "", fmt.Errorf("%s: call plan has no argument for parameter %d", fn.CName, i)
		}
	}
	m.Call = fmt.Sprintf("%s.%s(%s)", capi, m.CVar, strings.Join(args, ", "))
	if lengthFailure != "" && !slices.ContainsFunc(m.Convs, func(c wrapperConv) bool { return c.Failure != "" }) {
		return m, "", fmt.Errorf("%s: length failure helper requires a sized input", fn.CName)
	}
	if b.CopyReturn != "" {
		helper, err := lookupHelper(b.CopyReturn, "int32")
		if err != nil {
			return m, "", err
		}
		m.CopyLength, m.CopyLengthC = helper, b.CopyReturn
		switch {
		case ret.Kind == classify.SizedStrRet && raw.ReturnGoType == "*byte":
			m.Result, m.Zero, m.Return = "string", `""`, "string(unsafe.Slice(cRet, cLen))"
		case ret.Kind == classify.SizedBytesRet && raw.ReturnGoType == "unsafe.Pointer":
			m.Result, m.Zero, m.Return = "[]byte", "nil", "append([]byte(nil), unsafe.Slice((*byte)(cRet), cLen)...)"
		default:
			return m, "", fmt.Errorf("%s: incompatible sized buffer ABI", fn.CName)
		}
		return m, "", nil
	}
	return lowerWrapperResult(m, b, raw, ret, w, public)
}

func lowerWrapperResult(m wrapperMethod, b classify.Binding, raw loweredFunction, ret *classify.Marshal, w Wrappers, public func(cmodel.Type, string) (string, bool, error)) (wrapperMethod, string, error) {
	fn, isRC := b.Func, m.IsRC
	conversion := func(public, raw string) string { return fmt.Sprintf("pending-conversion:%s->%s", public, raw) }
	if m.Errmsg != "" && !isRC {
		return m, "pending-marshal:errmsgOut-without-result-code", nil
	}
	if m.Errmsg != "" && (m.Ctor != nil || len(m.Outs) > 0 || len(b.DoneCodes) > 0) {
		return m, "pending-marshal:errmsgOut-with-results", nil
	}
	if m.Ctor != nil && (len(m.Outs) > 0 || len(b.DoneCodes) > 0) {
		return m, "pending-marshal:outHandle-with-results", nil
	}
	if b.RunsCallbacks && !isRC {
		return m, "", fmt.Errorf("%s: callback errors require a result-code return", fn.CName)
	}
	m.Done = b.DoneCodes

	switch {
	case ret == nil:
	case ret.Kind == classify.ResultCode:
		m.IsError = true
		if m.Recv != nil && !b.UnrecordedErrors {
			m.ErrFunc = m.Recv.Var + "." + w.Helpers.LastError
		} else {
			m.ErrFunc = w.Helpers.StaticError
		}
		if b.RunsCallbacks {
			if m.Recv == nil || w.Helpers.Callback == "" {
				return m, "", fmt.Errorf("%s: callback errors require a receiver and a Callback helper", fn.CName)
			}
			m.Callback = m.Recv.Var + "." + w.Helpers.Callback
		}
	case ret.Kind == classify.BoolInt:
		m.Result, m.Zero, m.Return = "bool", "false", "cRet != 0"
	case ret.Kind == classify.BorrowedStrRet:
		m.Result, m.Zero = "string", `""`
		switch raw.ReturnGoType {
		case "string":
			m.Return = "cRet"
		case "*byte":
			m.Return = w.Helpers.PtrString + "(cRet)"
		case "uintptr":
			m.Return = w.Helpers.AddrString + "(cRet)"
		default:
			return m, conversion("string", raw.ReturnGoType), nil
		}
	case ret.Kind == classify.OwnedStrRet:
		if raw.ReturnGoType != "*byte" {
			return m, conversion("owned string", raw.ReturnGoType), nil
		}
		m.Result, m.Zero, m.Return = "string", `""`, w.Helpers.OwnedString+"(cRet)"
	default:
		typ, ok, err := public(fn.ReturnType, "return")
		if err != nil {
			return m, "", err
		}
		if !ok {
			return m, "pending-type:" + cmodel.Spelling(fn.ReturnType), nil
		}
		m.Result, m.Zero, m.Return = typ, "0", "cRet"
		if typ != raw.ReturnGoType {
			m.Return = typ + "(cRet)"
		}
	}
	return m, "", nil
}
