package cmodel

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Typedefs maps a typedef name to its selected declaration.
type Typedefs map[string]Typedef

// SelectTypedefs coalesces identical declarations and requires an explicit
// choice for ambiguous declarations from conditional branches.
func SelectTypedefs(input []Typedef, choices map[string]string) (Typedefs, error) {
	selected := make(Typedefs)
	for _, td := range input {
		if choice, ok := choices[td.Name]; ok && choice != TypedefSpelling(td) && (choice != "funcptr" || td.Kind != TypedefFuncPtr) {
			continue
		}
		if prev, ok := selected[td.Name]; ok && TypedefSpelling(prev) != TypedefSpelling(td) {
			return nil, fmt.Errorf("conflicting typedef %s (%s vs %s)", td.Name, TypedefSpelling(prev), TypedefSpelling(td))
		}
		selected[td.Name] = td
	}
	for _, name := range slices.Sorted(maps.Keys(choices)) {
		choice := choices[name]
		// Specs can also operate on partial headers that omit the typedef entirely.
		for _, td := range input {
			if td.Name == name && selected[name].Name == "" {
				return nil, fmt.Errorf("typedef %s has no alternative %q", name, choice)
			}
		}
	}
	return selected, nil
}

// TypedefSpelling returns the canonical spelling of a typedef target.
func TypedefSpelling(td Typedef) string {
	if td.Kind == TypedefFuncPtr {
		return Spelling(Type{Kind: TypeFuncPtr, Sig: td.Sig})
	}
	return Spelling(td.Type)
}

// Spelling returns a canonical, whitespace-normalized spelling of t.
func Spelling(t Type) string {
	if t.Kind == TypeFuncPtr && t.Sig != nil {
		args := make([]string, 0, len(t.Sig.Params)+1)
		for _, p := range t.Sig.Params {
			args = append(args, Spelling(p.Type))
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
		return prefix + "(" + strings.Join(args, ",") + ")->" + Spelling(t.Sig.ReturnType)
	}

	if t.Kind == TypePointer && t.Elem != nil {
		s := Spelling(*t.Elem) + "*"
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

// Resolve follows typedef aliases until t is not a known typedef name.
func (defs Typedefs) Resolve(t Type) (Type, error) {
	seen := make(map[string]bool)
	for t.Kind == TypeNamed {
		td, ok := defs[t.Name]
		if !ok {
			break
		}
		if seen[t.Name] {
			return Type{}, fmt.Errorf("cyclic typedef %s", t.Name)
		}
		seen[t.Name] = true
		if td.Kind == TypedefFuncPtr {
			return Type{Kind: TypeFuncPtr, Sig: td.Sig, Const: t.Const}, nil
		}
		target := td.Type
		target.Const = target.Const || t.Const
		t = target
	}
	return t, nil
}
