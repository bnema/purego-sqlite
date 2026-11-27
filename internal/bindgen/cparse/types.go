package cparse

import (
	"regexp"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

var (
	funcPtrRE = regexp.MustCompile(`^([\w\s*]+?)\(\s*\*\s*([A-Za-z_]\w*)?\s*\)\s*\((.*)\)$`)
	aliasRE   = regexp.MustCompile(`^([\w\s*]+?)(?:\s+|\b\s*(\*)\s*)([A-Za-z_]\w*)$`)
)

func takeToken(s string) (word, rest string) {
	i := strings.IndexAny(s, " \t\r\n")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

func parseType(s string) cmodel.Type {
	base, stars, pointer := strings.Cut(s, "*")
	t := qualifiedType(cmodel.TypeNamed, base)
	switch t.Name {
	case "void":
		t.Kind = cmodel.TypeVoid
	default:
		// Builtin arithmetic type spellings consist solely of these tokens.
		words := strings.Fields(t.Name)
		scalar := len(words) != 0
		for _, word := range words {
			switch word {
			case "char", "short", "int", "long", "signed", "unsigned", "float", "double", "_Bool":
			default:
				scalar = false
			}
		}
		if scalar {
			t.Kind = cmodel.TypeScalar
		}
	}
	if pointer {
		for _, qual := range strings.Split(stars, "*") {
			elem := t
			t = qualifiedType(cmodel.TypePointer, qual)
			t.Elem = &elem
		}
	}
	return t
}

func qualifiedType(kind cmodel.TypeKind, s string) cmodel.Type {
	t := cmodel.Type{Kind: kind}
	var words []string
	for _, word := range strings.Fields(s) {
		if word == "const" {
			t.Const = true
		} else if kind != cmodel.TypePointer {
			words = append(words, word)
		}
	}
	t.Name = strings.Join(words, " ")
	return t
}

func (p parser) parseFuncPtr(s string) (string, *cmodel.FuncSig, bool) {
	m := funcPtrRE.FindStringSubmatch(s)
	if m == nil {
		return "", nil, false
	}
	params, variadic := p.parseParams(m[3])
	return m[2], &cmodel.FuncSig{ReturnType: parseType(m[1]), Params: params, IsVariadic: variadic}, true
}

func (p parser) parseTypedef(line string) (cmodel.Typedef, bool) {
	keyword, decl := takeToken(line)
	decl, ok := strings.CutSuffix(decl, ";")
	if keyword != "typedef" || !ok {
		return cmodel.Typedef{}, false
	}
	decl = strings.TrimSpace(decl)
	if name, sig, ok := p.parseFuncPtr(decl); ok && name != "" {
		return cmodel.Typedef{Name: name, Kind: cmodel.TypedefFuncPtr, Sig: sig}, true
	}
	m := aliasRE.FindStringSubmatch(decl)
	if m == nil {
		return cmodel.Typedef{}, false
	}
	base, _ := takeToken(m[1])
	switch base {
	case "struct", "union", "enum":
		return cmodel.Typedef{}, false // aggregate declarations are outside the simple alias subset
	}
	return cmodel.Typedef{Name: m[3], Kind: cmodel.TypedefAlias, Type: parseType(m[1] + m[2])}, true
}
