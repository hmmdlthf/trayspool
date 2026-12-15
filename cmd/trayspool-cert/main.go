// Command trayspool-cert makes and shows the local certificate for wss://127.0.0.1.
//
//	trayspool-cert make <dir>   make the certificate if it is missing or about to expire
//	trayspool-cert show <dir>   print the current one
//
// Both print the certificate's Info as JSON.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/hmmdlthf/trayspool/tlscert"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 || (args[0] != "make" && args[0] != "show") {
		fmt.Fprintln(stderr, "usage: trayspool-cert make|show <folder>")
		return 1
	}
	var info tlscert.Info
	var err error
	if args[0] == "make" {
		info, err = tlscert.Make(args[1], time.Now())
	} else {
		info, err = tlscert.Load(args[1])
	}
	if err != nil {
		fmt.Fprintln(stderr, "trayspool-cert:", err)
		return 1
	}
	if err := json.NewEncoder(stdout).Encode(info); err != nil {
		fmt.Fprintln(stderr, "trayspool-cert:", err)
		return 1
	}
	return 0
}
