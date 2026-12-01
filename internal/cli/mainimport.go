package cli

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"

	"golang.org/x/tools/go/packages"
)

// addBundleImport adds a blank import of bundlePath to the func main file of
// each main package in modDir that lacks it. It skips files that don't parse,
// which loading the packages reports later.
func addBundleImport(
	env []string, modDir, bundlePath string,
) (changed []string, err error) {
	// No types: the module may not type-check before
	// go.mod requires the bundle's imports.
	pkgs, err := packages.Load(&packages.Config{
		Dir: modDir, Env: env, Mode: packages.NeedName | packages.NeedFiles,
	}, "./...")
	if err != nil {
		return nil, fmt.Errorf("listing packages: %w", err)
	}
	for _, pkg := range pkgs {
		if pkg.Name != "main" {
			continue
		}
		file, err := addImportToMainFile(pkg.GoFiles, bundlePath)
		if err != nil {
			return changed, err
		}
		if file != "" {
			changed = append(changed, file)
		}
	}
	return changed, nil
}

// addImportToMainFile adds a blank import of importPath to the file declaring
// func main, unless a file imports it already. It returns the changed file, if any.
func addImportToMainFile(files []string, importPath string) (string, error) {
	fset := token.NewFileSet()
	var mainFile *ast.File
	var mainPath string
	var mainSrc []byte
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if err != nil {
			return "", nil
		}
		if slices.ContainsFunc(f.Imports, func(s *ast.ImportSpec) bool {
			return specPath(s) == importPath
		}) {
			return "", nil
		}
		if declaresMain(f) {
			mainFile, mainPath, mainSrc = f, path, src
		}
	}
	if mainFile == nil {
		return "", nil
	}
	src, err := format.Source(insertImport(fset, mainFile, mainSrc, importPath))
	if err != nil {
		return "", fmt.Errorf("formatting %s: %w", mainPath, err)
	}
	info, err := os.Stat(mainPath)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(mainPath, src, info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("writing %s: %w", mainPath, err)
	}
	return mainPath, nil
}

// insertImport adds a blank import of importPath to src, the source of f:
// as a new group in the last import block, or else as its own declaration,
// which keeps import "C" and its preamble intact.
func insertImport(
	fset *token.FileSet, f *ast.File, src []byte, importPath string,
) []byte {
	spec := "_ " + strconv.Quote(importPath)
	var last *ast.GenDecl
	for _, decl := range f.Decls {
		if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.IMPORT {
			last = d
		}
	}
	var at int
	var text string
	switch {
	case last == nil:
		at, text = fset.Position(f.Name.End()).Offset, "\n\nimport "+spec
	case last.Lparen.IsValid() && !importsC(last):
		at, text = fset.Position(last.Rparen).Offset, "\n"+spec+"\n"
	default:
		at, text = fset.Position(last.End()).Offset, "\n\nimport "+spec
	}
	return slices.Concat(src[:at], []byte(text), src[at:])
}

// importsC reports whether d imports "C", the pseudo-package of cgo.
func importsC(d *ast.GenDecl) bool {
	return slices.ContainsFunc(d.Specs, func(s ast.Spec) bool {
		return specPath(s.(*ast.ImportSpec)) == "C"
	})
}

func specPath(s *ast.ImportSpec) string {
	path, _ := strconv.Unquote(s.Path.Value)
	return path
}

func declaresMain(f *ast.File) bool {
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Recv == nil && fn.Name.Name == "main" {
			return true
		}
	}
	return false
}
