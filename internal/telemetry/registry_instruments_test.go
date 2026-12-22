package telemetry

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestRegistryMatchesRegisteredInstruments compares the registry, as Weaver resolved it into
// semconv/metrics.go, with every instrument the exporter records on, both ways and with its kind.
// The emitter creates an instrument on the first Gauge, Counter or Histogram call for a name, so
// those calls are the complete instrument set.
func TestRegistryMatchesRegisteredInstruments(t *testing.T) {
	root := filepath.Join("..", "..")
	generated, err := os.ReadFile(filepath.Join("semconv", "metrics.go"))
	if err != nil {
		t.Fatal(err)
	}
	declared := regexp.MustCompile(`(?m)^// (\w+) is the (gauge|counter|histogram) `)
	registry := map[string]string{}
	for _, m := range declared.FindAllStringSubmatch(string(generated), -1) {
		registry[m[1]+"Name"] = m[2]
	}

	kinds := map[string]string{"Gauge": "gauge", "emitGauge": "gauge", "emitAge": "gauge", "Counter": "counter", "Histogram": "histogram"}
	registered := map[string]string{}
	fset := token.NewFileSet()
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var method string
				switch fn := call.Fun.(type) {
				case *ast.SelectorExpr:
					method = fn.Sel.Name
				case *ast.Ident:
					method = fn.Name
				}
				kind, ok := kinds[method]
				if !ok {
					return true
				}
				for _, arg := range call.Args {
					sel, ok := arg.(*ast.SelectorExpr)
					if !ok {
						continue
					}
					if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "semconv" || !strings.HasSuffix(sel.Sel.Name, "Name") {
						continue
					}
					if old, seen := registered[sel.Sel.Name]; seen && old != kind {
						t.Errorf("%s is recorded as both %s and %s", sel.Sel.Name, old, kind)
					}
					registered[sel.Sel.Name] = kind
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	names := map[string]bool{}
	for name := range registry {
		names[name] = true
	}
	for name := range registered {
		names[name] = true
	}
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	for _, name := range sorted {
		if registry[name] != registered[name] {
			t.Errorf("semconv.%s: registry instrument %q, exporter records %q", name, registry[name], registered[name])
		}
	}
}
