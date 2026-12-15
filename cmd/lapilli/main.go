// Command lapilli judges alert rules against what actually went wrong: which
// firings caught an incident, which were noise, and which incidents no alert
// caught.
package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// version is set at release time with -ldflags "-X main.version=v0.4.0".
var version = "dev"

const usage = `lapilli judges your alert rules against what actually went wrong.

Each firing gets a stone, the way Roman juries voted: white when it caught an
incident, black when nothing was wrong. Count a rule's stones over a week and
you know whether it earns its page; an incident with no stone is one your
alerts missed.

Usage:
  lapilli demo [--serve]             see it on sample data, with nothing
                                     to connect: a report, or serve's
                                     pages on this machine
  lapilli verdict --rules FILE --prometheus URL --incidents FILE
                                     replay rules against history
  lapilli verdict --alerts --prometheus URL --incidents FILE
                                     judge what Prometheus fired
  lapilli serve --rules DIR --prometheus URL
                                     keep judging, every hour, into a
                                     ledger with a web UI
  lapilli preflight [serve's flags]  what serve will meet before it is
                                     deployed: reads, writes nothing
  lapilli ledger copy --ledger DIR --to-url-file FILE
                                     copy a ledger into Postgres
  lapilli impact suggest --prometheus URL
                                     which --impact queries the history
                                     has the metrics of: reads, chooses
                                     nothing
  lapilli hooks --host HOST --repositories FILE --secret-file FILE
                                     the doorbell of the watch: checks a
                                     code host's webhook and wakes it; a
                                     chat command, off unless enabled
  lapilli edit-values FILE KEY VALUE set one key of a values file in place,
                                     as the changes recipes do
  lapilli rendered plan|check --input FILE
                                     for the changes recipes: where a
                                     rendered rule's value is set
  lapilli version

Run "lapilli verdict -h", "lapilli serve -h", "lapilli preflight -h",
"lapilli ledger -h", "lapilli impact -h", "lapilli hooks -h" or
"lapilli demo -h" for the options.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "verdict":
		return runVerdict(rest, stdout, stderr)
	case "serve":
		return runServe(rest, stdout, stderr)
	case "preflight":
		return runPreflight(rest, stdout, stderr)
	case "ledger":
		return runLedger(rest, stdout, stderr)
	case "impact":
		return runImpact(rest, stdout, stderr)
	case "demo":
		return runDemo(rest, stdout, stderr)
	case "hooks":
		return runHooks(rest, stdout, stderr)
	case "edit-values":
		return runEditValues(rest, stdout, stderr)
	case "rendered":
		return runRendered(rest, stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, "lapilli", buildVersion())
		return 0
	case "help", "-h", "--help":
		switch {
		case len(rest) > 0 && rest[0] == "verdict":
			fmt.Fprint(stdout, verdictUsage)
		case len(rest) > 0 && rest[0] == "serve":
			fmt.Fprint(stdout, serveUsage)
		case len(rest) > 0 && rest[0] == "preflight":
			fmt.Fprint(stdout, preflightUsage)
		case len(rest) > 0 && rest[0] == "ledger":
			fmt.Fprint(stdout, ledgerUsage)
		case len(rest) > 0 && rest[0] == "impact":
			fmt.Fprint(stdout, impactUsage)
		case len(rest) > 0 && rest[0] == "hooks":
			fmt.Fprint(stdout, hooksUsage)
		case len(rest) > 0 && rest[0] == "demo":
			fmt.Fprint(stdout, demoUsage)
		case len(rest) > 0 && rest[0] == "edit-values":
			fmt.Fprint(stdout, editValuesUsage)
		case len(rest) > 0 && rest[0] == "rendered":
			fmt.Fprint(stdout, renderedUsage)
		default:
			fmt.Fprint(stdout, usage)
		}
		return 0
	default:
		fmt.Fprintf(stderr, "lapilli: unknown command %q\n", cmd)
		return 2
	}
}

// buildVersion is the release's version, or the module version when installed
// with "go install ...@vX.Y.Z".
func buildVersion() string {
	if version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return version
}
