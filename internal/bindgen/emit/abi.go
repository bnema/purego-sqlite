package emit

import (
	"fmt"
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
	lower := func(t cmodel.Type, raw string, result bool) (string, error) {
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
	var err error
	out.ReturnGoType, err = lower(fn.ReturnType, fn.ReturnCType, true)
	if err != nil {
		return out, fmt.Errorf("%s return: %w", fn.CName, err)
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
		dst.GoType, err = lower(p.Type, p.CType, false)
		if err != nil {
			return out, fmt.Errorf("%s parameter %d: %w", fn.CName, i, err)
		}
	}
	sanitizeParams(&out)
	return out, nil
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
			if _, err := parser.ParseExpr(typ.To); err != nil {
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
