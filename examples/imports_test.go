// Package examples_test checks that the example programs, which stand for
// tools outside this module, build on its public packages alone.
package examples_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/uubk/icx-gnmi/v2/internal/runfiles"
)

const (
	module   = "github.com/uubk/icx-gnmi/v2"
	internal = "/internal/"
	examples = "examples"
	// sourceTree names the go.mod of the tree of Go files a test under Bazel
	// is given, as a runfiles path; examples/BUILD.bazel sets it.
	sourceTree = "ICX_SOURCE_TREE"
)

// root is the directory of the module: under Bazel that of the tree the test
// is given, under go test the one above the working directory.
func root(t *testing.T) string {
	t.Helper()
	rloc := os.Getenv(sourceTree)
	if rloc == "" {
		return ".."
	}
	mod, err := runfiles.Path(rloc)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(mod)
}

// imports are the import paths of the Go files in dir, tests left out.
func imports(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("Go files of %s: %v, %v", dir, files, err)
	}
	var out []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(out, path) {
				out = append(out, path)
			}
		}
	}
	return out
}

// closure is every import path the package rel of the module at root links:
// its imports, and those of the packages of this module among them.
func closure(t *testing.T, root, rel string, seen map[string]bool) {
	t.Helper()
	for _, path := range imports(t, filepath.Join(root, filepath.FromSlash(rel))) {
		if seen[path] {
			continue
		}
		seen[path] = true
		if rest, ok := strings.CutPrefix(path, module+"/"); ok {
			closure(t, root, rest, seen)
		}
	}
}

// A program outside the module cannot import a package under internal.
func TestExamplesImportPublicPackagesOnly(t *testing.T) {
	dir := filepath.Join(root(t), examples)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		checked++
		for _, path := range imports(t, filepath.Join(dir, e.Name())) {
			if strings.Contains(path+"/", internal) {
				t.Errorf("examples/%s imports %s", e.Name(), path)
			}
		}
	}
	if checked < 2 {
		t.Errorf("%d examples checked", checked)
	}
}

// The recovery tool links what reaches a switch and plans a change: no
// internal package, no gRPC and no gNMI.
func TestRecoveryLinksNoGateway(t *testing.T) {
	seen := map[string]bool{}
	closure(t, root(t), examples+"/recovery", seen)
	if !seen[module+"/apply"] || !seen[module+"/fastiron"] {
		t.Fatalf("the closure lacks the packages of the module: %v", seen)
	}
	for path := range seen {
		if strings.Contains(path+"/", internal) || strings.HasPrefix(path, "google.golang.org/grpc") || strings.HasPrefix(path, "github.com/openconfig/gnmi") ||
			path == module+"/gnmi" || path == module+"/device" || path == module+"/gateway" {
			t.Errorf("examples/recovery links %s", path)
		}
	}
}
