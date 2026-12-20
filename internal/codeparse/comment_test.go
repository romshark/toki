package codeparse_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/codeparse"
)

// TestLeadingComment makes sure a TIK gets only the comment that starts
// the line above it, without comment markers and directives.
func TestLeadingComment(t *testing.T) {
	const src = `package main

func main() {
	retries := 3 // Retry 3 times.
	f("Saved")

	//nolint:forbidigo // Fine in this CLI.
	f("Deleted")

	/* The title of the dialog. */
	f("Settings")

	//go:generate echo
	// Greeting on the start page,
	// shown once.
	f("Hello")

	x := g(
		// The label of the button.
		f("OK"),
	) // Trailing.
	f("Cancel")
	_, _ = retries, x
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", src, parser.ParseComments)
	require.NoError(t, err)
	starts := codeparse.LineCodeStarts(fset, file)
	got := make(map[string]string)
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if fn, ok := call.Fun.(*ast.Ident); ok && fn.Name == "f" {
			text := call.Args[0].(*ast.BasicLit).Value
			got[text] = codeparse.LeadingComment(fset, file, starts, call)
		}
		return true
	})
	require.Equal(t, map[string]string{
		`"Saved"`:    "",
		`"Deleted"`:  "",
		`"Settings"`: "The title of the dialog.",
		`"Hello"`:    "Greeting on the start page, shown once.",
		`"OK"`:       "The label of the button.",
		`"Cancel"`:   "",
	}, got)
}
