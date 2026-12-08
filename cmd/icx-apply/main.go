package main

import (
	"fmt"
	"os"

	"github.com/uubk/icx-gnmi/internal/applycli"
)

func main() {
	if err := applycli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
