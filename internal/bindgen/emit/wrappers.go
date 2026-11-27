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
}

// Reserved local names in generated bodies.
var wrapperLocals = []string{"cHandle", "cErr", "cRC", "cOK"}

type wrapperParam struct{ Name, Type string }
type wrapperConv struct{ Local, Name string }

type wrapperMethod struct {
	CName, GoName, CVar string
	Recv                *WrapperReceiver
	Params              []wrapperParam
	Convs               []wrapperConv
	Call                string // qualified raw call expression
	Result              string // public result type, empty for void
	IsError             bool
	Zero                string // value returned for a closed receiver
	Return              string // expression returned for value results
	ErrFunc             string // error builder for result codes
}

type wrapperFile struct {
	GeneratorName, PackageName, CAPIImportPath, CAPI, SuccessCode string
	Helpers                                                       WrapperHelpers
	Methods                                                       []wrapperMethod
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
		files[key].Methods = append(files[key].Methods, m)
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
	for _, p := range b.Params {
		if p.Kind != classify.Receiver && p.Kind != classify.Scalar {
			return m, "pending-marshal:" + p.Kind.String(), nil
		}
	}
	for _, r := range b.Results {
		switch r.Kind {
		case classify.Scalar, classify.BoolInt, classify.ResultCode:
		default:
			return m, "pending-marshal:" + r.Kind.String(), nil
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
	args := make([]string, 0, len(raw.Params))
	for i, p := range raw.Params {
		if i == 0 && m.Recv != nil {
			args = append(args, "cHandle")
			continue
		}
		typ, ok := public(fn.Params[i].Type)
		if !ok {
			return m, "pending-type:" + cmodel.Spelling(fn.Params[i].Type), nil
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
		m.Params = append(m.Params, wrapperParam{Name: name, Type: typ})
		switch {
		case typ == p.GoType:
			args = append(args, name)
		case typ == "int" && p.GoType == "int32":
			local := fmt.Sprintf("cArg%d", i)
			m.Convs = append(m.Convs, wrapperConv{Local: local, Name: name})
			args = append(args, local)
		default:
			return m, fmt.Sprintf("pending-conversion:%s->%s", typ, p.GoType), nil
		}
	}
	m.Call = fmt.Sprintf("%s.%s(%s)", capi, m.CVar, strings.Join(args, ", "))

	var ret *classify.Marshal
	if len(b.Results) > 0 {
		ret = &b.Results[len(b.Results)-1]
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
		m.Result, m.Zero, m.Return = "bool", "false", "%s != 0"
	default:
		typ, ok := public(fn.ReturnType)
		if !ok {
			return m, "pending-type:" + cmodel.Spelling(fn.ReturnType), nil
		}
		m.Result, m.Zero, m.Return = typ, "0", "%s"
		if typ != raw.ReturnGoType {
			m.Return = typ + "(%s)"
		}
	}
	if m.Return != "" {
		m.Return = fmt.Sprintf(m.Return, m.Call)
	}
	return m, "", nil
}
