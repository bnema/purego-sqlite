package emit

import (
	"fmt"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

type typedefs map[string]cmodel.Typedef

// selectTypedefs coalesces identical declarations and requires an explicit
// choice for ambiguous declarations from conditional branches.
func selectTypedefs(input []cmodel.Typedef, choices map[string]string) (typedefs, error) {
	selected := make(typedefs)
	for _, td := range input {
		if choice, ok := choices[td.Name]; ok && choice != typedefSpelling(td) && !(choice == "funcptr" && td.Kind == cmodel.TypedefFuncPtr) {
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

func lowerABI(fn *cmodel.Function, defs typedefs, mappings map[string]string, overrides map[int]string) error {
	lower := func(t cmodel.Type, raw string, result bool) (string, error) {
		resolved, err := defs.resolve(t)
		if err != nil {
			return "", err
		}
		if resolved.Kind == cmodel.TypeVoid && result {
			return "", nil
		}
		if resolved.Kind == cmodel.TypeFuncPtr {
			return "uintptr", nil
		}
		if result && resolved.Kind == cmodel.TypePointer && resolved.Elem != nil {
			elem, err := defs.resolve(*resolved.Elem)
			if err != nil {
				return "", err
			}
			if elem.Kind == cmodel.TypeScalar && elem.Name == "char" && !elem.Const {
				return "*byte", nil
			}
		}
		key := strings.ReplaceAll(strings.Join(strings.Fields(raw), " "), " *", "*")
		if goType, ok := mappings[key]; ok && goType != "" {
			return goType, nil
		}
		spelling := typeSpelling(resolved)
		if goType, ok := mappings[spelling]; ok && goType != "" {
			return goType, nil
		}
		if resolved.Const {
			resolved.Const = false
			if goType, ok := mappings[typeSpelling(resolved)]; ok && goType != "" {
				return goType, nil
			}
		}
		if resolved.Kind == cmodel.TypePointer {
			return "unsafe.Pointer", nil
		}
		return "", fmt.Errorf("unmapped by-value type %q", raw)
	}
	var err error
	fn.ReturnGoType, err = lower(fn.ReturnType, fn.ReturnCType, true)
	if err != nil {
		return fmt.Errorf("%s return: %w", fn.CName, err)
	}
	for i := range fn.Params {
		p := &fn.Params[i]
		if goType, ok := overrides[i]; ok {
			p.GoType = goType
			continue
		}
		p.GoType, err = lower(p.Type, p.CType, false)
		if err != nil {
			return fmt.Errorf("%s parameter %d: %w", fn.CName, i, err)
		}
	}
	return nil
}

func validateOverrides(hdr *cmodel.Header, cfg Config) error {
	counts := make(map[string]int)
	for _, f := range hdr.Functions {
		counts[f.CName] = len(f.Params)
	}
	for name, overrides := range cfg.ParamOverrides {
		count, ok := counts[name]
		if !ok {
			return fmt.Errorf("parameter override for unknown function %s", name)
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
		seen := make(map[int]bool)
		for _, n := range o.Arities {
			if n < 0 {
				return fmt.Errorf("%s: negative variadic arity %d", o.Name, n)
			}
			if seen[n] {
				return fmt.Errorf("%s: duplicate variadic arity %d", o.Name, n)
			}
			seen[n] = true
		}
	}
	return nil
}

func validateVariadic(fn cmodel.Function, defs typedefs) error {
	needsFloat := func(t cmodel.Type, goType string) bool {
		t, _ = defs.resolve(t)
		switch goType {
		case "float32", "float64", "complex64", "complex128":
			return true
		}
		return t.Kind == cmodel.TypeScalar && (strings.Contains(t.Name, "float") || strings.Contains(t.Name, "double"))
	}
	if needsFloat(fn.ReturnType, fn.ReturnGoType) {
		return fmt.Errorf("%s: variadic return needs floating-point ABI", fn.CName)
	}
	for i, p := range fn.Params {
		if needsFloat(p.Type, p.GoType) {
			return fmt.Errorf("%s: variadic parameter %d needs floating-point ABI", fn.CName, i)
		}
	}
	return nil
}
