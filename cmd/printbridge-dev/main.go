// Command printbridge-dev runs the bridge headless for development: it prints to files, and only
// the origins given with -allow can connect.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"

	printbridge "github.com/hmmdlthf/printbridge"
	"github.com/hmmdlthf/printbridge/job"
	"github.com/hmmdlthf/printbridge/protocol"
	"github.com/hmmdlthf/printbridge/store"
)

// refuseAll is the Approver of the dev runner: there is no prompt, so a site that is not
// pre-allowed is refused. Nothing is stored, so -allow can be changed and the runner restarted.
type refuseAll struct{}

func (refuseAll) Ask(_ context.Context, origin string) (store.Decision, error) {
	return store.Unknown, fmt.Errorf("%s is not allowed: start with -allow %s", origin, origin)
}

// noPick fails for a role no -role flag mapped.
func noPick(_ context.Context, role string, _ []protocol.PrinterInfo) (string, error) {
	return "", fmt.Errorf("role %q is not mapped: start with -role %q", role, role+"=<printer>")
}

func main() {
	data := flag.String("data", "./dev-data", "directory for settings.json and jobs/")
	out := flag.String("out", "./dev-out", "directory the print jobs are written to")
	printers := flag.String("printers", "Receipt58,Office", "comma-separated printer names to offer")
	receipt := flag.String("receipt", "Receipt58=58", `comma-separated receipt printers as "Name=rollMM" (58 or 80)`)
	roles := flag.String("role", "receipt=Receipt58", `comma-separated role mappings as "role=Printer"`)
	allow := flag.String("allow", "", "comma-separated origins allowed without a prompt, e.g. http://localhost:8080")
	flag.Parse()

	if err := run(*data, *out, *printers, *receipt, *roles, *allow); err != nil {
		log.Fatal(err)
	}
}

func run(data, out, printers, receipt, roles, allow string) error {
	b, err := printbridge.New(printbridge.Config{
		DataDir:  data,
		Spooler:  &job.FileSpooler{Dir: out, Names: split(printers)},
		Approver: refuseAll{},
		Pick:     noPick,
		Version:  "dev",
	})
	if err != nil {
		return err
	}
	st := b.Store()
	for _, o := range split(allow) {
		if err := st.SetSite(o, store.Allowed); err != nil {
			return err
		}
	}
	for _, kv := range split(receipt) {
		name, mm, ok := strings.Cut(kv, "=")
		n, err := strconv.Atoi(mm)
		if !ok || err != nil || (n != 58 && n != 80) {
			return fmt.Errorf(`-receipt %q: want "Name=58" or "Name=80"`, kv)
		}
		if err := st.SetReceipt(store.ReceiptPrinter{Name: name, RollMM: n}); err != nil {
			return err
		}
	}
	for _, kv := range split(roles) {
		role, printer, ok := strings.Cut(kv, "=")
		if !ok || role == "" || printer == "" {
			return fmt.Errorf(`-role %q: want "role=Printer"`, kv)
		}
		if err := st.SetRolePrinter(role, printer); err != nil {
			return err
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log.Printf("printbridge-dev: ws://%s, writing jobs to %s", printbridge.PlainAddr, out)
	if err := b.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
