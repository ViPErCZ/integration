// Command integration is the reference CLI of the integration framework: it
// runs an adapter against a YAML configuration and writes canonical records
// as JSON Lines. It doubles as a living example of library usage — real
// deployments embed the library and supply their own consumer.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
)

const version = "0.1.0"

const usage = `integration — framework pro inbound integrace katalogových dat

Použití:
  integration run      -c config.yaml [-mode full|delta] [-since RFC3339]
                     [-only products,categories] [-o out.jsonl] [-errors err.jsonl] [-v]
  integration validate -c config.yaml [-v]      # bez výstupu, exit 1 při chybách záznamů
  integration adapters                          # seznam registrovaných adapterů
  integration version
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(ctx, os.Args[2:], false)
	case "validate":
		err = cmdRun(ctx, os.Args[2:], true)
	case "adapters":
		cmdAdapters()
	case "version":
		fmt.Printf("integration %s (%s)\n", version, buildInfo())
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "neznámý příkaz %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "integration: %v\n", err)
		os.Exit(1)
	}
}

func cmdAdapters() {
	for _, f := range registry {
		info := f.Info()
		delta := "full only"
		if info.SupportsDelta {
			delta = "full+delta"
		}
		fmt.Printf("%-12s v%-8s %-10s entities: %v\n", f.Name, info.Version, delta, info.Entities)
	}
}

func buildInfo() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		return bi.GoVersion
	}
	return "unknown"
}
