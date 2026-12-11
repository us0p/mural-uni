// Package architecture enforces the clean-architecture dependency rule:
// source dependencies point inwards only.
//
//	domain          → standard library only
//	usecase         → domain (+ standard library)
//	adapter         → usecase, domain, third-party libraries; never infrastructure
//	infrastructure  → usecase, domain, third-party libraries; never adapter
//	cmd             → anything (composition root)
package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "mural-uni.local/college-api-go"

type layer string

const (
	domainLayer   layer = "domain"
	usecaseLayer  layer = "usecase"
	adapterLayer  layer = "adapter"
	infraLayer    layer = "infrastructure"
	unknownLayer  layer = ""
	internalAlias       = module + "/internal/"
)

func layerOf(importPath string) layer {
	rest, ok := strings.CutPrefix(importPath, internalAlias)
	if !ok {
		return unknownLayer
	}
	first, _, _ := strings.Cut(rest, "/")
	switch layer(first) {
	case domainLayer, usecaseLayer, adapterLayer, infraLayer:
		return layer(first)
	}
	return unknownLayer
}

func isStdlib(importPath string) bool {
	first, _, _ := strings.Cut(importPath, "/")
	return !strings.Contains(first, ".")
}

// violation returns why `from` may not import `imp`, or "" if allowed.
func violation(from layer, fromPkg, imp string) string {
	to := layerOf(imp)
	internal := strings.HasPrefix(imp, module+"/")
	switch from {
	case domainLayer:
		if !isStdlib(imp) && to != domainLayer {
			return "domain may only depend on the standard library"
		}
	case usecaseLayer:
		if internal && to != domainLayer && imp != fromPkg {
			if to == usecaseLayer {
				return "use cases must not depend on each other; share types via domain"
			}
			return "use cases may only depend on domain"
		}
		if !internal && !isStdlib(imp) {
			return "use cases must not depend on third-party libraries"
		}
	case adapterLayer:
		if to == infraLayer {
			return "adapters must not depend on infrastructure"
		}
	case infraLayer:
		if to == adapterLayer {
			return "infrastructure must not depend on adapters"
		}
	case unknownLayer:
	}
	return ""
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func TestDependencyRule(t *testing.T) {
	root := moduleRoot(t)
	fset := token.NewFileSet()
	checked := 0

	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		pkg := module + "/" + filepath.ToSlash(rel)
		from := layerOf(pkg)
		if from == unknownLayer {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		checked++
		for _, spec := range f.Imports {
			imp, _ := strconv.Unquote(spec.Path.Value)
			if why := violation(from, pkg, imp); why != "" {
				t.Errorf("%s imports %s: %s", filepath.ToSlash(strings.TrimPrefix(path, root+"/")), imp, why)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no files checked")
	}
}

func TestViolationRules(t *testing.T) {
	cases := []struct {
		from layer
		imp  string
		ok   bool
	}{
		{domainLayer, "errors", true},
		{domainLayer, "github.com/danielgtaylor/huma/v2", false},
		{domainLayer, internalAlias + "usecase/role", false},
		{usecaseLayer, internalAlias + "domain", true},
		{usecaseLayer, "net/http", true}, // std is allowed, review keeps HTTP out
		{usecaseLayer, "github.com/jackc/pgx/v5", false},
		{usecaseLayer, internalAlias + "adapter/postgres", false},
		{usecaseLayer, internalAlias + "usecase/stats", false},
		{adapterLayer, internalAlias + "usecase/role", true},
		{adapterLayer, internalAlias + "infrastructure/jwt", false},
		{infraLayer, internalAlias + "usecase/authn", true},
		{infraLayer, internalAlias + "adapter/rest", false},
	}
	for _, c := range cases {
		if got := violation(c.from, internalAlias+string(c.from)+"/x", c.imp) == ""; got != c.ok {
			t.Errorf("%s → %s: allowed=%v, want %v", c.from, c.imp, got, c.ok)
		}
	}
}
