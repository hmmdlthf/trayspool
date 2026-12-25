// Command trayspool-dev runs the bridge headless for development: it prints to files, and only
// allowed origins can connect. -allow stores origins as allowed in -data, so they stay allowed on
// later runs with the same -data.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"

	"github.com/hmmdlthf/trayspool"
	"github.com/hmmdlthf/trayspool/job"
	"github.com/hmmdlthf/trayspool/protocol"
	"github.com/hmmdlthf/trayspool/store"
)

// refuseAll is the Approver of the dev runner: there is no prompt, so a site that is not allowed
// is refused. Nothing is stored for it, so it can be allowed with -allow on a later run.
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
	setup := flag.String("model", "", `comma-separated printer models as "Name=model-id", e.g. "Label=tsc-te200"`)
	allow := flag.String("allow", "", "comma-separated origins to store as allowed in -data, e.g. http://localhost:8080")
	flag.Parse()

	if err := run(*data, *out, *printers, *receipt, *roles, *setup, *allow); err != nil {
		log.Fatal(err)
	}
}

func run(data, out, printers, receipt, roles, setup, allow string) error {
	b, err := trayspool.New(trayspool.Config{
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
	receipts, err := parseReceipts(receipt, split(printers))
	if err != nil {
		return err
	}
	for _, p := range receipts {
		if err := st.SetReceipt(p); err != nil {
			return err
		}
	}
	for _, kv := range split(setup) {
		name, model, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf(`-model %q: want "Name=model-id"`, kv)
		}
		if err := b.Setup(protocol.PrinterSetup{Name: name, Model: model}); err != nil {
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
	log.Printf("trayspool-dev: ws://%s, writing jobs to %s", trayspool.PlainAddr, out)
	if err := b.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// parseReceipts reads the -receipt flag: "Name=rollMM" entries naming printers of -printers.
func parseReceipts(flagValue string, printers []string) ([]store.ReceiptPrinter, error) {
	var out []store.ReceiptPrinter
	for _, kv := range split(flagValue) {
		name, mm, ok := strings.Cut(kv, "=")
		n, err := strconv.Atoi(mm)
		if !ok || err != nil || (n != 58 && n != 80) || name == "" {
			return nil, fmt.Errorf(`-receipt %q: want "Name=58" or "Name=80"`, kv)
		}
		if !slices.Contains(printers, name) {
			return nil, fmt.Errorf("-receipt %q: %q is not one of -printers", kv, name)
		}
		out = append(out, store.ReceiptPrinter{Name: name, RollMM: n})
	}
	return out, nil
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
