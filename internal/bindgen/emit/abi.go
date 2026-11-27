package emit

import (
	"fmt"
	"go/token"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

type typedefs map[string]cmodel.Typedef

// selectTypedefs coalesces identical declarations and requires an explicit
// choice for ambiguous declarations from conditional branches.
func selectTypedefs(input []cmodel.Typedef, choices map[string]string) (typedefs, error) {
	selected := make(typedefs)
	for _, td := range input {
		if choice, ok := choices[td.Name]; ok && choice != typedefSpelling(td) && (choice != "funcptr" || td.Kind != cmodel.TypedefFuncPtr) {
			continue
		}
		if prev, ok := selected[td.Name]; ok && typedefSpelling(prev) != typedefSpelling(td) {
			return nil, fmt.Errorf("conflicting typedef %s (%s vs %s)", td.Name, typedefSpelling(prev), typedefSpelling(td))
		}
		selected[td.Name] = td
	}
	for name, choice := range choices {
		// Specs can also operate on partial headers that omit the typedef entirely.
		for _, td := range input {
			if td.Name == name && selected[name].Name == "" {
				return nil, fmt.Errorf("typedef %s has no alternative %q", name, choice)
			}
		}
	}
	return selected, nil
}

func typedefSpelling(td cmodel.Typedef) string {
	if td.Kind == cmodel.TypedefFuncPtr {
		return typeSpelling(cmodel.Type{Kind: cmodel.TypeFuncPtr, Sig: td.Sig})
	}
	return typeSpelling(td.Type)
}

func typeSpelling(t cmodel.Type) string {
	if t.Kind == cmodel.TypeFuncPtr && t.Sig != nil {
		args := make([]string, 0, len(t.Sig.Params)+1)
		for _, p := range t.Sig.Params {
			args = append(args, typeSpelling(p.Type))
		}
		if t.Sig.IsVariadic {
			args = append(args, "...")
		}
		prefix := "funcptr"
		if t.Sig.CallConv != "" {
			prefix += " " + t.Sig.CallConv
		}
		if t.Const {
			prefix += " const"
		}
		return prefix + "(" + strings.Join(args, ",") + ")->" + typeSpelling(t.Sig.ReturnType)
	}

	if t.Kind == cmodel.TypePointer && t.Elem != nil {
		s := typeSpelling(*t.Elem) + "*"
		if t.Const {
			s += " const"
		}
		return s
	}
	if t.Const {
		return "const " + t.Name
	}
	return t.Name
}

func (defs typedefs) resolve(t cmodel.Type) (cmodel.Type, error) {
	seen := make(map[string]bool)
	for t.Kind == cmodel.TypeNamed {
		td, ok := defs[t.Name]
		if !ok {
			break
		}
		if seen[t.Name] {
			return cmodel.Type{}, fmt.Errorf("cyclic typedef %s", t.Name)
		}
		seen[t.Name] = true
		if td.Kind == cmodel.TypedefFuncPtr {
			return cmodel.Type{Kind: cmodel.TypeFuncPtr, Sig: td.Sig, Const: t.Const}, nil
		}
		target := td.Type
		target.Const = target.Const || t.Const
		t = target
	}
	return t, nil
}

func lowerABI(fn cmodel.Function, defs typedefs, cfg Config) (loweredFunction, error) {
	out := loweredFunction{CName: fn.CName, GoName: cfg.goName(fn.CName), IsVariadic: fn.IsVariadic, Params: make([]loweredParam, len(fn.Params))}
	if !token.IsIdentifier(out.GoName) || out.GoName == "_" {
		return out, fmt.Errorf("%s: invalid Go function name %q", fn.CName, out.GoName)
	}
	lower := func(t cmodel.Type, raw string, result bool) (string, error) {
		resolved, err := defs.resolve(t)
		if err != nil {
			return "", err
		}
		if result && resolved.Kind == cmodel.TypeVoid {
			return "", nil
		}
		original, target := typeSpelling(t), typeSpelling(resolved)
		if resolved.Kind == cmodel.TypePointer && resolved.Elem != nil {
			elem, err := defs.resolve(*resolved.Elem)
			if err != nil {
				return "", err
			}
			resolved.Elem = &elem
			target = typeSpelling(resolved)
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
			if v := cfg.CTypes[typeSpelling(resolved)]; v != "" {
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
		// Preserve synthetic names for inline callbacks in generated bindings.
		if p.CName != "" && p.Type.Kind != cmodel.TypeFuncPtr {
			dst.GoName = cfg.goName(p.CName)
			if !token.IsIdentifier(dst.GoName) {
				return out, fmt.Errorf("%s: invalid Go parameter name %q", fn.CName, dst.GoName)
			}
		}
		if v, ok := cfg.ParamOverrides[fn.CName][i]; ok {
			dst.GoType = v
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
	counts := make(map[string]int)
	for _, f := range hdr.Functions {
		counts[f.CName] = len(f.Params)
	}
	for name, overrides := range cfg.ParamOverrides {
		count, ok := counts[name]
		if !ok {
			if err := missing("parameter", name); err != nil {
				return err
			}
			continue
		}
		for i, typ := range overrides {
			if i < 0 || i >= count {
				return fmt.Errorf("%s: parameter override index %d out of range", name, i)
			}
			if strings.TrimSpace(typ) == "" {
				return fmt.Errorf("%s: empty Go type for parameter %d", name, i)
			}
		}
	}
	for _, o := range cfg.Overrides {
		fixed, ok := counts[o.Name]
		if !ok {
			if err := missing("function", o.Name); err != nil {
				return err
			}
			continue
		}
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
	}
	return nil
}

func validateVariadic(fn cmodel.Function, lowered loweredFunction, defs typedefs) error {
	needsFloat := func(t cmodel.Type, goType string) bool {
		t, _ = defs.resolve(t)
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
