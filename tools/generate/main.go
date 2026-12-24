// Command generate rewrites the committed YANG modules under yang/: bazel
// run //:generate, or go run ./tools/generate in the repository's root.
// With -release it also records their revisions, which a later run keeps
// a changed module from reusing.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"

	"github.com/uubk/icx-gnmi/v2/gateway"
)

func main() {
	release := flag.Bool("release", false, "record the revisions of the modules as released, in yang/revisions.txt")
	flag.Parse()
	// Where bazel run was started; empty under go run.
	dir := filepath.Join(os.Getenv("BUILD_WORKSPACE_DIRECTORY"), "yang")
	if err := kit.Generate(gateway.Kind(), dir, *release); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
