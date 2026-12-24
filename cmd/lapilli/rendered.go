package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	renders "lapilli.dev/internal/rendered"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// What the changes recipes call to write a change into the values a rule is
// rendered from (docs/design/rendered-changes.md).

// exitRefused says the change is for a person: the reason is on stdout.
const exitRefused = 3

const editValuesUsage = `lapilli edit-values sets one key of a YAML values file in place, changing
nothing else of the file, as the changes recipes do for rules rendered from
a template (docs/changing-rules.md).

Usage:
  lapilli edit-values [options] FILE KEY VALUE

  FILE   a values file of one YAML document, not a link
  KEY    the key, its keys separated by dots, such as alerts.checkout.for
  VALUE  a duration such as 15m, or a number such as 0.05

  --kind duration|number
              what VALUE must be (default: either)
  --add       add the key when the file doesn't set it

It exits 3, and says why, when the value can't be written by editing the
file: a list or a mapping there, an anchor, a merge, braces, more than one
document, or a key it doesn't set without --add.
`

const renderedUsage = `lapilli rendered finds where a rendered rule's for or threshold is set in
the values its template reads, or where Kustomize's files may set it, or
which line of a template writes its for, and holds a render with that value
written to the one without. The changes recipes call it
(docs/changing-rules.md); the input is a file they write.

Usage:
  lapilli rendered plan --input FILE    for Helm: which file and key to write
  lapilli rendered places --input FILE  for Kustomize: the files with the
                                        value written in each place that
                                        could set it, to be built and checked
  lapilli rendered probe --input FILE   for a for written in a template: the
                                        template with each line that could set
                                        it given a duration of its own
  lapilli rendered line --input FILE    which line it is, from the render with
                                        those durations
  lapilli rendered check --input FILE   that only that value changed

It prints JSON. It exits 3, and says why, when the change is for a person.
`

func runEditValues(args []string, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "lapilli edit-values: %s\nRun \"lapilli edit-values -h\" for the options.\n", verdict.Clean(fmt.Sprintf(format, a...)))
		return 2
	}
	var kind string
	add := false
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := strings.Cut(a, "=")
		switch {
		// A value may start with -, as a number below zero does.
		case len(rest) > 0 || a == "" || a[0] != '-':
			rest = append(rest, a)
		case name == "-h" || name == "--help":
			fmt.Fprint(stdout, editValuesUsage)
			return 0
		case name == "--add" && !hasVal:
			add = true
		case name == "--kind":
			if !hasVal {
				if i+1 >= len(args) {
					return fail("--kind needs a value")
				}
				i++
				val = args[i]
			}
			kind = val
		default:
			return fail("unknown option %s", name)
		}
	}
	if len(rest) != 3 {
		return fail("want FILE KEY VALUE")
	}
	file, key, value := rest[0], rest[1], rest[2]
	k := rules.ValueKind(kind)
	switch k {
	case rules.DurationValue, rules.NumberValue:
	case "":
		if k = rules.DurationValue; rules.CheckValue(k, value) != nil {
			k = rules.NumberValue
		}
	default:
		return fail("--kind is duration or number")
	}
	path, err := rules.ValuePath(key)
	if err != nil {
		return fail("%v", err)
	}
	if err := rules.CheckValue(k, value); err != nil {
		return fail("%v", err)
	}
	st, err := os.Lstat(file)
	if err != nil {
		fmt.Fprintf(stderr, "lapilli edit-values: %s\n", verdict.Clean(err.Error()))
		return 1
	}
	if !st.Mode().IsRegular() || st.Size() > rules.MaxValuesFile {
		fmt.Fprintf(stdout, "%s is not a file of at most %d bytes\n", verdict.Clean(file), rules.MaxValuesFile)
		return exitRefused
	}
	data, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintf(stderr, "lapilli edit-values: %s\n", verdict.Clean(err.Error()))
		return 1
	}
	out, _, err := rules.SetValue(data, path, k, value, add)
	if err != nil {
		fmt.Fprintln(stdout, verdict.Clean(err.Error()))
		return exitRefused
	}
	if err := os.WriteFile(file, out, st.Mode().Perm()); err != nil {
		fmt.Fprintf(stderr, "lapilli edit-values: %s\n", verdict.Clean(err.Error()))
		return 1
	}
	return 0
}

func runRendered(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, renderedUsage)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	cmd := args[0]
	var file string
	switch {
	case (cmd == "plan" || cmd == "places" || cmd == "probe" || cmd == "line" || cmd == "check") && len(args) == 3 && args[1] == "--input":
		file = args[2]
	default:
		fmt.Fprintf(stderr, "lapilli rendered: want plan, places, probe, line or check, and --input FILE\nRun \"lapilli rendered -h\" for the options.\n")
		return 2
	}
	fail := func(err error) int {
		if renders.Refused(err) {
			fmt.Fprintln(stdout, verdict.Clean(err.Error()))
			return exitRefused
		}
		fmt.Fprintf(stderr, "lapilli rendered %s: %s\n", cmd, verdict.Clean(err.Error()))
		return 1
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return fail(err)
	}
	var in renders.Input
	if err := json.Unmarshal(data, &in); err != nil {
		return fail(fmt.Errorf("--input: %w", err))
	}
	var out any
	switch cmd {
	case "plan":
		out, err = renders.MakePlan(in)
	case "places":
		out, err = renders.MakeCandidates(in)
	case "probe":
		out, err = renders.MakeProbe(in)
	case "line":
		out, err = renders.MakeLine(in)
	default:
		out, err = renders.Verify(context.Background(), in)
	}
	if err != nil {
		return fail(err)
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return fail(err)
	}
	return 0
}
