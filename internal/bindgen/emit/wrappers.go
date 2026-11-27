package emit

import (
	"fmt"
	"go/token"
	"path/filepath"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/classify"
	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/naming"
)

// Wrappers configures safe Go wrappers generated from classified bindings
// into a hand-written public package. Only bindings whose parameters and
// results are plain scalars are emitted; the others are reported as pending.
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
}

// WrapperHelpers names hand-written helpers called by generated code.
type WrapperHelpers struct {
	Handle       string // method (h unsafe.Pointer, err error) on each receiver
	LastError    string // method (rc int32) error on each receiver
	StaticError  string // func (rc int32) error for bindings without a receiver
	Load         string // func() error loading the library
	NotAvailable string // func(symbol string) error for absent optional symbols
	Int32        string // func(int) (int32, bool) range-checked conversion for error results
	Clamp        string // func(int) int32 saturating conversion for value results
	RangeError   string // func(name string) error
	Nullable     string // func(string) *byte: nil for "", else a NUL-terminated copy
	PtrString    string // func(*byte) string copying a borrowed C string; nil gives ""
	AddrString   string // func(uintptr) string copying a borrowed C string; 0 gives ""
	OwnedString  string // func(*byte) string copying then freeing a C string; nil gives ""
	Errmsg       string // func(err error, msg *byte) error: frees msg and, if err is set, uses msg as its message
}

// Reserved local names in generated bodies; cArg<N> locals are reserved per call.
var wrapperLocals = []string{"cHandle", "cErr", "cRC", "cRet", "cOK"}

type wrapperParam struct{ Name, Type string }

// wrapperConv declares Local before the call. Checked conversions return
// RangeError for Name when Expr reports failure through cOK.
type wrapperConv struct {
	Local, Name, Expr string
	Checked           bool
}

type wrapperMethod struct {
	CName, GoName, CVar string
	Recv                *WrapperReceiver
	Notes               []string
	Params              []wrapperParam
	Convs               []wrapperConv
	KeepAlive           []string
	Errmsg              string // *byte local receiving an error message
	Call                string // qualified raw call expression
	Result              string // public result type, empty for void
	IsError             bool
	Zero                string // value returned for a closed receiver
	Return              string // expression of cRet returned for value results
	ErrFunc             string // error builder for result codes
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
	if logf == nil {
		logf = func(string, ...any) {}
	}
	capi := w.CAPIImportPath[strings.LastIndex(w.CAPIImportPath, "/")+1:]
	if !token.IsIdentifier(capi) {
		return nil, fmt.Errorf("raw import path %q does not end in an identifier", w.CAPIImportPath)
	}
	defs, err := cmodel.SelectTypedefs(hdr.Typedefs, cfg.TypedefChoice)
	if err != nil {
		return nil, err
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
		m, reason, err := lowerWrapper(b, defs, cfg, w, receivers, capi)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			pending[b.Func.CName] = reason
			continue
		}
		key := ""
		if m.Recv != nil {
			key = m.Recv.GoType
		}
		f := files[key]
		f.Methods = append(f.Methods, m)
		f.Runtime = f.Runtime || len(m.KeepAlive) > 0
		f.Unsafe = f.Unsafe || m.Errmsg != ""
	}
	write := func(key, path string) error {
		out, err := emitTemplate("wrappers.tmpl", files[key])
		if err != nil {
			return fmt.Errorf("emit %s: %w", path, err)
		}
		return writeFile(root, path, out, logf)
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

func countMethods(files map[string]*wrapperFile) int {
	n := 0
	for _, f := range files {
		n += len(f.Methods)
	}
	return n
}

func lowerWrapper(b classify.Binding, defs cmodel.Typedefs, cfg Config, w Wrappers, receivers map[string]*WrapperReceiver, capi string) (wrapperMethod, string, error) {
	fn := b.Func
	m := wrapperMethod{CName: fn.CName, GoName: b.GoName}
	if b.Receiver != nil {
		if m.Recv = receivers[b.Receiver.GoType]; m.Recv == nil {
			return m, "pending-receiver:" + b.Receiver.GoType, nil
		}
	}
	marshals := make(map[int]classify.Marshal, len(b.Params))
	for _, p := range b.Params {
		switch p.Kind {
		case classify.Receiver, classify.Scalar, classify.StrIn, classify.StrInNullable, classify.ErrmsgOut:
		default:
			return m, "pending-marshal:" + p.Kind.String(), nil
		}
		marshals[p.Index] = p
	}
	var ret *classify.Marshal
	if n := len(b.Results); n > 0 && b.Results[n-1].Index == classify.ReturnIndex {
		ret = &b.Results[n-1]
		switch ret.Kind {
		case classify.Scalar, classify.BoolInt, classify.ResultCode, classify.BorrowedStrRet, classify.OwnedStrRet:
		default:
			return m, "pending-marshal:" + ret.Kind.String(), nil
		}
	}
	raw, err := lowerABI(fn, defs, cfg)
	if err != nil {
		return m, "", err
	}
	m.CVar = raw.GoName
	public := func(t cmodel.Type) (string, bool) {
		r, err := defs.Resolve(t)
		if err != nil {
			return "", false
		}
		v, ok := w.PublicTypes[cmodel.Spelling(r)]
		return v, ok
	}
	reserved := map[string]bool{}
	for _, l := range wrapperLocals {
		reserved[l] = true
	}
	if m.Recv != nil {
		reserved[m.Recv.Var] = true
	}
	for i := range raw.Params {
		reserved[fmt.Sprintf("cArg%d", i)] = true
	}
	conversion := func(public, rawType string) string {
		return fmt.Sprintf("pending-conversion:%s->%s", public, rawType)
	}
	args := make([]string, 0, len(raw.Params))
	for i, p := range raw.Params {
		marshal, local := marshals[i], fmt.Sprintf("cArg%d", i)
		if marshal.Kind == classify.Receiver {
			args = append(args, "cHandle")
			continue
		}
		if marshal.Kind == classify.ErrmsgOut {
			if p.GoType != "unsafe.Pointer" || m.Errmsg != "" {
				return m, conversion("errmsg", p.GoType), nil
			}
			m.Errmsg = local
			args = append(args, "unsafe.Pointer(&"+local+")")
			continue
		}
		name := p.GoName // synthetic for unnamed and keyword parameters
		if c := fn.Params[i].CName; c != "" {
			if camel := naming.LowerCamel(c); token.IsIdentifier(camel) && !goKeywords[camel] {
				name = camel
			}
		}
		if reserved[name] {
			return m, "", fmt.Errorf("%s: parameter %s collides with a generated local", fn.CName, name)
		}
		reserved[name] = true
		switch marshal.Kind {
		case classify.StrIn:
			if p.GoType != "string" {
				return m, conversion("string", p.GoType), nil
			}
			m.Params = append(m.Params, wrapperParam{Name: name, Type: "string"})
			args = append(args, name)
			continue
		case classify.StrInNullable:
			if p.GoType != "*byte" {
				return m, conversion("nullable string", p.GoType), nil
			}
			m.Params = append(m.Params, wrapperParam{Name: name, Type: "string"})
			m.Notes = append(m.Notes, fmt.Sprintf("An empty %s passes NULL.", name))
			m.Convs = append(m.Convs, wrapperConv{Local: local, Expr: fmt.Sprintf("%s(%s)", w.Helpers.Nullable, name)})
			m.KeepAlive = append(m.KeepAlive, local)
			args = append(args, local)
			continue
		}
		typ, ok := public(fn.Params[i].Type)
		if !ok {
			return m, "pending-type:" + cmodel.Spelling(fn.Params[i].Type), nil
		}
		m.Params = append(m.Params, wrapperParam{Name: name, Type: typ})
		switch {
		case typ == p.GoType:
			args = append(args, name)
		case typ == "int" && p.GoType == "int32":
			conv := wrapperConv{Local: local, Name: name, Expr: fmt.Sprintf("%s(%s)", w.Helpers.Clamp, name)}
			if ret != nil && ret.Kind == classify.ResultCode {
				conv.Expr, conv.Checked = fmt.Sprintf("%s(%s)", w.Helpers.Int32, name), true
			}
			m.Convs = append(m.Convs, conv)
			args = append(args, local)
		default:
			return m, conversion(typ, p.GoType), nil
		}
	}
	m.Call = fmt.Sprintf("%s.%s(%s)", capi, m.CVar, strings.Join(args, ", "))
	if m.Errmsg != "" && (ret == nil || ret.Kind != classify.ResultCode) {
		return m, "pending-marshal:errmsgOut-without-result-code", nil
	}

	switch {
	case ret == nil:
	case ret.Kind == classify.ResultCode:
		m.Result, m.IsError = "error", true
		if m.Recv != nil {
			m.ErrFunc = m.Recv.Var + "." + w.Helpers.LastError
		} else {
			m.ErrFunc = w.Helpers.StaticError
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
		typ, ok := public(fn.ReturnType)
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
