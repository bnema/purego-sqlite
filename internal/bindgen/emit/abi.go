package emit

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

func lowerABI(fn cmodel.Function, defs cmodel.Typedefs, cfg Config) (loweredFunction, error) {
	out := loweredFunction{CName: fn.CName, GoName: cfg.goName(fn.CName), IsVariadic: fn.IsVariadic, Params: make([]loweredParam, len(fn.Params))}
	if !token.IsIdentifier(out.GoName) || out.GoName == "_" {
		return out, fmt.Errorf("%s: invalid Go function name %q", fn.CName, out.GoName)
	}

	var err error
	if v, ok := cfg.ReturnOverrides[fn.CName]; ok {
		out.ReturnGoType = v.To
	} else {
		out.ReturnGoType, err = lowerType(fn.ReturnType, fn.ReturnCType, true, false, defs, cfg)
		if err != nil {
			return out, fmt.Errorf("%s return: %w", fn.CName, err)
		}
	}
	for i, p := range fn.Params {
		dst := &out.Params[i]
		dst.CType = cmodel.Spelling(p.Type)
		// Preserve synthetic names for inline callbacks in generated bindings.
		if p.CName != "" && p.Type.Kind != cmodel.TypeFuncPtr {
			dst.GoName = cfg.goName(p.CName)
			if !token.IsIdentifier(dst.GoName) {
				return out, fmt.Errorf("%s: invalid Go parameter name %q", fn.CName, dst.GoName)
			}
		}
		if v, ok := cfg.ParamOverrides[fn.CName][i]; ok {
			dst.GoType = v.To
			continue
		}
		dst.GoType, err = lowerType(p.Type, p.CType, false, false, defs, cfg)
		if err != nil {
			return out, fmt.Errorf("%s parameter %d: %w", fn.CName, i, err)
		}
	}
	sanitizeParams(&out)
	return out, nil
}

func lowerType(t cmodel.Type, raw string, result, callback bool, defs cmodel.Typedefs, cfg Config) (string, error) {
	resolved, err := defs.Resolve(t)
	if err != nil {
		return "", err
	}
	if result && resolved.Kind == cmodel.TypeVoid {
		return "", nil
	}
	original, target := cmodel.Spelling(t), cmodel.Spelling(resolved)
	if resolved.Kind == cmodel.TypePointer && resolved.Elem != nil {
		elem, err := defs.Resolve(*resolved.Elem)
		if err != nil {
			return "", err
		}
		// Callback context and indirect pointers are transported as machine words.
		if callback && !result && (elem.Kind == cmodel.TypeVoid || elem.Kind == cmodel.TypePointer || elem.Kind == cmodel.TypeFuncPtr) {
			return "uintptr", nil
		}
		resolved.Elem = &elem
		target = cmodel.Spelling(resolved)
	}
	if result {
		if v := cfg.ReturnTypes[original]; v != "" {
			return v, nil
		}
	}
	if v := cfg.CTypes[original]; v != "" && original != target {
		return v, nil
	}
	if result {
		if v := cfg.ReturnTypes[target]; v != "" {
			return v, nil
		}
	}
	if v := cfg.CTypes[target]; v != "" {
		return v, nil
	}
	if resolved.Const {
		resolved.Const = false
		if v := cfg.CTypes[cmodel.Spelling(resolved)]; v != "" {
			return v, nil
		}
	}
	switch resolved.Kind {
	case cmodel.TypeFuncPtr:
		return "uintptr", nil
	case cmodel.TypePointer:
		return "unsafe.Pointer", nil
	}
	return "", fmt.Errorf("unmapped by-value type %q", raw)
}

// callbackResultType reports whether a callback can return goType in an
// integer register: nothing, an integer, a bool, or a pointer.
func callbackResultType(goType string) bool {
	switch goType {
	case "", "bool", "uintptr", "unsafe.Pointer",
		"int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64":
		return true
	}
	return strings.HasPrefix(goType, "*")
}

// checkGoType accepts a Go type expression such as uintptr, *byte or
// unsafe.Pointer, and rejects other expressions such as 1+2.
func checkGoType(s string) error {
	e, err := parser.ParseExpr(s)
	if err != nil {
		return err
	}
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			e = t.X
			continue
		case *ast.Ident:
			return nil
		case *ast.SelectorExpr:
			if _, ok := t.X.(*ast.Ident); ok {
				return nil
			}
		case *ast.ArrayType:
			if t.Len == nil {
				e = t.Elt
				continue
			}
		}
		return fmt.Errorf("%q is not a type", s)
	}
}

func lowerCallbacks(fn cmodel.Function, goName string, defs cmodel.Typedefs, cfg Config) ([]loweredFunction, error) {
	var callbacks []loweredFunction
	for i, p := range fn.Params {
		t, err := defs.Resolve(p.Type)
		if err != nil {
			return nil, err
		}
		if t.Kind != cmodel.TypeFuncPtr {
			continue
		}
		// Number only callback parameters, in declaration order. Keep a defined
		// type for each role even when two roles have the same ABI shape.
		cb := loweredFunction{GoName: fmt.Sprintf("%sCallback%d", goName, len(callbacks)+1)}
		cb.Doc = fmt.Sprintf("parameter %d of %s", i, fn.CName)
		if !p.Unnamed && p.CName != "" {
			cb.Doc = fmt.Sprintf("parameter %d (%s) of %s", i, p.CName, fn.CName)
		}
		if t.Sig == nil || t.Sig.IsVariadic {
			return nil, fmt.Errorf("%s parameter %d: missing or variadic callback signature", fn.CName, i)
		}
		cb.ReturnGoType, err = lowerType(t.Sig.ReturnType, cmodel.Spelling(t.Sig.ReturnType), true, true, defs, cfg)
		if err != nil {
			return nil, fmt.Errorf("%s return: %w", cb.GoName, err)
		}
		if !callbackResultType(cb.ReturnGoType) {
			return nil, fmt.Errorf("%s return: native callbacks cannot return %s", cb.GoName, cb.ReturnGoType)
		}
		for j, arg := range t.Sig.Params {
			typ, err := lowerType(arg.Type, arg.CType, false, true, defs, cfg)
			if err != nil {
				return nil, fmt.Errorf("%s parameter %d: %w", cb.GoName, j, err)
			}
			cb.Params = append(cb.Params, loweredParam{GoName: fmt.Sprintf("arg%d", j), GoType: typ})
		}
		callbacks = append(callbacks, cb)
	}
	return callbacks, nil
}

func validateOverrides(hdr *cmodel.Header, cfg Config, logf func(string, ...any)) error {
	maxSyscallArgs := cfg.MaxSyscallArgs
	if maxSyscallArgs == 0 {
		maxSyscallArgs = 15
	}
	if maxSyscallArgs < 0 {
		return fmt.Errorf("negative SyscallN argument limit %d", maxSyscallArgs)
	}

	missing := func(kind, name string) error {
		err := fmt.Errorf("%s override for unknown function %s", kind, name)
		if !cfg.AllowMissingOverrides {
			return err
		}
		logf("warning: %v", err)
		return nil
	}
	functions := make(map[string]cmodel.Function)
	for _, f := range hdr.Functions {
		functions[f.CName] = f
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.ReturnOverrides)) {
		v := cfg.ReturnOverrides[name]
		if strings.TrimSpace(v.From) == "" {
			return fmt.Errorf("%s: empty C type for return override", name)
		}
		if err := checkGoType(v.To); err != nil {
			return fmt.Errorf("%s: invalid Go type for return override: %w", name, err)
		}
		if fn, ok := functions[name]; ok {
			if got := cmodel.Spelling(fn.ReturnType); got != v.From {
				return fmt.Errorf("%s: incompatible return override: expected %s, got %s", name, v.From, got)
			}
		} else if err := missing("return", name); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.ParamOverrides)) {
		overrides := cfg.ParamOverrides[name]
		fn, ok := functions[name]

		for _, i := range slices.Sorted(maps.Keys(overrides)) {
			typ := overrides[i]
			if i < 0 || ok && i >= len(fn.Params) {
				return fmt.Errorf("%s: parameter override index %d out of range", name, i)
			}
			if strings.TrimSpace(typ.From) == "" {
				return fmt.Errorf("%s: empty C type for parameter %d", name, i)
			}
			if err := checkGoType(typ.To); err != nil {
				return fmt.Errorf("%s: invalid Go type for parameter %d: %w", name, i, err)
			}
			if ok && cmodel.Spelling(fn.Params[i].Type) != typ.From {
				return fmt.Errorf("%s: incompatible parameter override %d: expected %s, got %s", name, i, typ.From, cmodel.Spelling(fn.Params[i].Type))
			}
		}
		if !ok {
			if err := missing("parameter", name); err != nil {
				return err
			}
		}
	}
	seenOverrides := map[string]bool{}
	for _, o := range cfg.Overrides {
		if seenOverrides[o.Name] || o.Skip && len(o.Arities) > 0 {
			return fmt.Errorf("%s: invalid or duplicate function override", o.Name)
		}
		seenOverrides[o.Name] = true
		fn, ok := functions[o.Name]
		fixed := len(fn.Params)

		seen := make(map[int]bool)
		for _, n := range o.Arities {
			if n < 0 {
				return fmt.Errorf("%s: negative variadic arity %d", o.Name, n)
			}
			if seen[n] {
				return fmt.Errorf("%s: duplicate variadic arity %d", o.Name, n)
			}
			if n < fixed {
				return fmt.Errorf("%s: variadic arity %d below %d fixed parameters", o.Name, n, fixed)
			}
			if n > maxSyscallArgs {
				return fmt.Errorf("%s: variadic arity %d exceeds SyscallN limit %d", o.Name, n, maxSyscallArgs)
			}
			seen[n] = true
		}
		if !ok {
			if err := missing("function", o.Name); err != nil {
				return err
			}
		}
		if ok && len(o.Arities) > 0 && !fn.IsVariadic {
			return fmt.Errorf("%s: arity override requires variadic declaration", o.Name)
		}
	}
	return nil
}

func validateVariadic(fn cmodel.Function, lowered loweredFunction, defs cmodel.Typedefs) error {
	needsFloat := func(t cmodel.Type, goType string) bool {
		t, _ = defs.Resolve(t)
		switch goType {
		case "float32", "float64", "complex64", "complex128":
			return true
		}
		return t.Kind == cmodel.TypeScalar && (strings.Contains(t.Name, "float") || strings.Contains(t.Name, "double"))
	}
	if needsFloat(fn.ReturnType, lowered.ReturnGoType) {
		return fmt.Errorf("%s: variadic return needs floating-point ABI", fn.CName)
	}
	for i, p := range fn.Params {
		if needsFloat(p.Type, lowered.Params[i].GoType) {
			return fmt.Errorf("%s: variadic parameter %d needs floating-point ABI", fn.CName, i)
		}
	}
	return nil
}
