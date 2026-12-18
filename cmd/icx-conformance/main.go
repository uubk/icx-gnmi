package main

import (
	"fmt"
	"os"

	"github.com/uubk/icx-gnmi/v2/internal/conformance"
)

func main() {
	if err := conformance.Main(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
