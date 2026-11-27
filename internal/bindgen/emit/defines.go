package emit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"regexp"
	"slices"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

func lowerDefines(defines []cmodel.Define, cfg cmodel.DefineConfig, logf func(string, ...any)) []cmodel.Define {
	pkg := types.NewPackage("bindings", "bindings")
	var out []cmodel.Define
	safeInts := make(map[string]bool)
	bareExprs := make(map[string]bool)
	for _, d := range defines {
		var reason error
		switch {
		case slices.Contains(cfg.SkipDefines, d.CName), cfg.SkipValue != nil && cfg.SkipValue(d.Value):
			reason = fmt.Errorf("excluded by spec")
		case pkg.Scope().Lookup(d.CName) != nil:
			reason = fmt.Errorf("already emitted")
		default:
			original := d.Value
			d.Value, reason = normalizeConstant(d.Value)
			if reason == nil {
				reason = checkConstant(pkg, d, safeInts, bareExprs, d.Value != original)
			}
		}
		if reason != nil {
			logf("skipping define %s: %v", d.CName, reason)
			continue
		}
		out = append(out, d)
	}
	return out
}

func checkConstant(pkg *types.Package, d cmodel.Define, safeInts, bareExprs map[string]bool, normalized bool) error {
	fset := token.NewFileSet()
	expr, err := parser.ParseExprFrom(fset, "", d.Value, 0)
	if err != nil {
		return fmt.Errorf("not a constant expression")
	}
	var invalid ast.Node
	var bareReference string
	ast.Inspect(expr, func(n ast.Node) bool {
		switch n := n.(type) {
		case nil, *ast.ParenExpr:
		case *ast.UnaryExpr:
			if n.Op != token.SUB && n.Op != token.XOR {
				invalid = n
			}
		case *ast.BinaryExpr:
			switch n.Op {
			case token.OR, token.AND, token.SHL, token.SHR, token.ADD, token.SUB, token.MUL:
			default:
				invalid = n
			}
		case *ast.BasicLit:
			switch n.Kind {
			case token.INT, token.FLOAT, token.STRING, token.CHAR:
			default:
				invalid = n
			}
		case *ast.Ident:
			if bareExprs[n.Name] {
				bareReference = n.Name
			}
			if pkg.Scope().Lookup(n.Name) == nil {
				invalid = n
			}
		default:
			invalid = n
		}
		return invalid == nil
	})
	if id, ok := invalid.(*ast.Ident); ok {
		return fmt.Errorf("references non-emitted name %s", id.Name)
	}
	if invalid != nil {
		return fmt.Errorf("unsupported constant expression")
	}
	if bareReference != "" {
		return fmt.Errorf("references unparenthesized expression macro %s", bareReference)
	}
	var info types.Info
	info.Types = make(map[ast.Expr]types.TypeAndValue)
	if err := types.CheckExpr(fset, pkg, token.NoPos, expr, &info); err != nil {
		return err
	}
	tv := info.Types[expr]
	if tv.Value == nil {
		return fmt.Errorf("not a constant expression")
	}
	switch tv.Value.Kind() {
	case constant.Int, constant.Float, constant.String:
	default:
		return fmt.Errorf("unsupported constant value")
	}
	// Go constants have unlimited precision and different operator precedence.
	// Keep compound expressions only when every intermediate fits signed C int,
	// and require explicit grouping where C and Go could parse them differently.
	signedInt := func(v constant.Value) bool {
		if v == nil || v.Kind() != constant.Int {
			return false
		}
		n, ok := constant.Int64Val(v)
		return ok && n >= -1<<31 && n < 1<<31
	}
	var check func(ast.Expr) bool
	check = func(e ast.Expr) bool {
		if !signedInt(info.Types[e].Value) {
			return false
		}
		switch n := e.(type) {
		case *ast.Ident:
			return safeInts[n.Name]
		case *ast.BasicLit:
			return n.Kind == token.INT
		case *ast.ParenExpr:
			return check(n.X)
		case *ast.UnaryExpr:
			return check(n.X)
		case *ast.BinaryExpr:
			for _, operand := range []ast.Expr{n.X, n.Y} {
				if child, ok := operand.(*ast.BinaryExpr); ok && child.Op != n.Op {
					return false
				}
			}
			if n.Op == token.SHL || n.Op == token.SHR {
				rhs, ok := constant.Int64Val(constant.ToInt(info.Types[n.Y].Value))
				if !ok || rhs < 0 || rhs >= 32 || constant.Sign(info.Types[n.X].Value) < 0 {
					return false
				}
			}
			return check(n.X) && check(n.Y)
		}
		return false
	}
	bare := expr
	for {
		p, ok := bare.(*ast.ParenExpr)
		if !ok {
			break
		}
		bare = p.X
	}
	switch bare.(type) {
	case *ast.BinaryExpr, *ast.UnaryExpr:
		if !check(expr) {
			return fmt.Errorf("cannot verify C arithmetic width, type, or precedence")
		}
	}
	safeInts[d.CName] = check(expr) && (!normalized || strings.Contains(d.Value, "^"))
	switch expr.(type) {
	case *ast.BinaryExpr, *ast.UnaryExpr:
		bareExprs[d.CName] = true
	}
	pkg.Scope().Insert(types.NewConst(token.NoPos, pkg, d.CName, tv.Type, tv.Value))
	return nil
}

// Tokenize quoted literals and C preprocessing numbers before parsing as Go.
var constantTokens = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[A-Za-z_][A-Za-z_0-9]*|(?:[0-9]|\.[0-9])(?:[eEpP][+-]|[A-Za-z_0-9.])*|[^\s]`)
var intLiteral = regexp.MustCompile(`(?i)^(0x[0-9a-f]+|0[0-7]*|[1-9][0-9]*)(u(?:ll|l)?|(?:ll|l)u?)?$`)
var floatLiteral = regexp.MustCompile(`(?i)^(?:(?:[0-9]+\.[0-9]*|\.[0-9]+)(?:e[+-]?[0-9]+)?|[0-9]+e[+-]?[0-9]+|0x(?:[0-9a-f]+\.?[0-9a-f]*|\.[0-9a-f]+)p[+-]?[0-9]+)[fl]?$`)

func normalizeConstant(value string) (string, error) {
	var b strings.Builder
	end := 0
	for _, span := range constantTokens.FindAllStringIndex(value, -1) {
		b.WriteString(value[end:span[0]])
		word := value[span[0]:span[1]]
		switch {
		case word == "^" || word == "/" || word == "%":
			return "", fmt.Errorf("unsupported C operator %q", word)
		case word == "~":
			word = "^"
		case word[0] >= '0' && word[0] <= '9' || len(word) > 1 && word[0] == '.':
			if m := intLiteral.FindStringSubmatch(word); m != nil {
				// Width and signedness affect arithmetic. Only erase suffixes on a
				// standalone integer literal; compound suffixed expressions are unsafe.
				if m[2] != "" && strings.TrimSpace(value) != word {
					return "", fmt.Errorf("integer suffix in compound expression")
				}
				word = m[1]
			} else if !floatLiteral.MatchString(word) || strings.HasSuffix(strings.ToLower(word), "f") || strings.HasSuffix(strings.ToLower(word), "l") {
				return "", fmt.Errorf("unsupported C numeric literal %q", word)
			}
		}
		b.WriteString(word)
		end = span[1]
	}
	b.WriteString(value[end:])
	return b.String(), nil
}
