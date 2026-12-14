// Command strata runs a single Strata node.
package main

import (
	"flag"
	"log/slog"
	"os"
)

func main() {
	dataDir := flag.String("data", "./data", "directory for node data")
	flag.Parse()

	slog.Info("strata node: not implemented yet", "data", *dataDir)
	os.Exit(1)
}
