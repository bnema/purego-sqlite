// Package emit renders Go bindings for C library symbols.
// Variadic wrappers use SyscallN and transport only machine words. They do
// not support floating-point arguments or returns, including variadic arguments
// whose types are not visible to the generator.
package emit

import (
	"bytes"
	"embed"
	"fmt"
	"go/format"
	"text/template"
)

//go:embed templates/*.tmpl
var templateFS embed.FS

func emitTemplate(name string, data templateData) (string, error) {
	tmpl, err := template.New("root").ParseFS(templateFS, "templates/*.tmpl")
	if err != nil {
		return "", fmt.Errorf("parse templates: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		return "", fmt.Errorf("execute %s: %w", name, err)
	}
	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return "", fmt.Errorf("format %s: %w\n%s", name, err, buf.String())
	}
	return string(formatted), nil
}
