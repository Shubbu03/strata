// Command stratactl is the command-line client for a Strata cluster.
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	addr := flag.String("addr", "localhost:7000", "address of any cluster node")
	flag.Parse()

	fmt.Fprintf(os.Stderr, "stratactl: not implemented yet (addr %s)\n", *addr)
	os.Exit(1)
}
