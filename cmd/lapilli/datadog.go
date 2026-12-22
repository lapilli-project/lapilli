package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"lapilli.dev/internal/datadog"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
)

// datadogFlags are --datadog and the flags that go with it
// (docs/design/datadog.md).
type datadogFlags struct {
	// base is --datadog's site, "" for none: monitors are read only with
	// one.
	base    string
	keys    datadog.Keys
	perHour float64
	step    time.Duration
	// other says a --datadog-... flag was given.
	other  string
	client *datadog.Client
}

// datadogTransport stands in for the network in tests.
var datadogTransport http.RoundTripper

// datadogSteps are what --datadog-step takes.
var datadogSteps = []time.Duration{10 * time.Second, 15 * time.Second, 20 * time.Second, 30 * time.Second, time.Minute}

// datadogFlag reads one of the --datadog flags.
func (f *verdictFlags) datadogFlag(name, val string) error {
	switch name {
	case "--datadog":
		base, err := datadog.Site(val)
		if err != nil {
			return fmt.Errorf("--datadog: %w", err)
		}
		f.dd.base = base
		return nil
	case "--datadog-api-key-file":
		f.dd.keys.APIKeyFile = val
	case "--datadog-app-key-file":
		f.dd.keys.AppKeyFile = val
	case "--datadog-token-file":
		f.dd.keys.TokenFile = val
	case "--datadog-max-rate":
		n, err := strconv.ParseFloat(val, 64)
		if err != nil || !(n >= prom.MinRate*3600) || n > 36000000 {
			return fmt.Errorf("--datadog-max-rate %s: want requests an hour, from %g, like 600", val, prom.MinRate*3600)
		}
		f.dd.perHour = n
	case "--datadog-step":
		d, err := parseDuration(val)
		if err != nil || !slices.Contains(datadogSteps, d) {
			return fmt.Errorf("--datadog-step %s: want 10s, 15s, 20s, 30s or 60s", val)
		}
		f.dd.step = d
	}
	f.dd.other = name
	return nil
}

// validDatadog checks the --datadog flags beside the others, and makes the
// client, its key files read once.
func (f *verdictFlags) validDatadog(serve bool) error {
	d := &f.dd
	switch {
	case serve && (d.base != "" || d.other != ""):
		return errors.New("lapilli serve doesn't take --datadog yet: lapilli verdict replays monitors (docs/design/datadog.md)")
	case d.base == "" && d.other != "":
		return fmt.Errorf("%s goes with --datadog", d.other)
	case d.base == "":
		return nil
	case len(f.rules) == 0 && f.rulesHistory == "":
		return errors.New("--datadog replays the monitors among --rules: give them as Datadog's monitor API answers them, or as Terraform's JSON")
	case f.checkContent:
		return errors.New("--check-content doesn't go with --datadog")
	}
	c, err := datadog.New(datadog.Options{Base: d.base, UserAgent: "lapilli/" + buildVersion(), Keys: d.keys, PerHour: d.perHour,
		MaxSamples: f.maxSamples, Transport: datadogTransport, Now: now})
	if err != nil {
		return err
	}
	d.client = c
	return nil
}

// readsOtherHistory reports whether the run asks --prometheus something
// whatever its rules: without --datadog, or beside it, such a run needs one.
func (f *verdictFlags) readsOtherHistory() bool {
	return f.dd.base == "" || f.alerts || f.anyImpact() || f.depends != "" || f.loadedRules || f.grafana != "" || f.ruler != "" || len(f.alarms) > 0
}

// withDatadog is h beside the Datadog monitors are replayed against.
func (f *verdictFlags) withDatadog(h history) history {
	if f.dd.client == nil {
		return h
	}
	return replay.WithDatadog(h, f.dd.client)
}

// sayDatadog says, before anything is asked, how many requests replaying the
// monitors of sets makes of Datadog, how long they take at its rate, and
// that the steps after the replays ask more.
func (f *verdictFlags) sayDatadog(w io.Writer, h history, sets ...[]replay.Version) {
	if f.dd.client == nil {
		return
	}
	n := replay.PlanEach(h, sets, f.opts.From, f.opts.To, f.step).By["datadog"]
	if n == 0 {
		return
	}
	// A metric's type is asked once, whatever monitors read it.
	metrics := map[string]bool{}
	for _, versions := range sets {
		for _, v := range versions {
			for _, r := range v.Rules {
				if r.Monitor != nil && r.Unsupported == "" {
					metrics[r.Monitor.Query.Metric] = true
				}
			}
		}
	}
	// How long is known only of a rate given: Datadog says its own limit
	// with its first answer.
	about := "at half the rate limit Datadog's answers say, or 600 an hour where they say none"
	if f.dd.perHour > 0 {
		took := time.Duration(float64(n+len(metrics)) / f.dd.perHour * float64(time.Hour))
		about = "under a minute"
		if took >= time.Minute {
			about = "about " + strconv.Itoa(int((took+time.Minute-1)/time.Minute)) + " minutes"
		}
		about += fmt.Sprintf(" at --datadog-max-rate %g an hour", f.dd.perHour)
	}
	// What asks more, as this run has it: --compare and --room don't take
	// --extras-timeout 0.
	more := ""
	switch {
	case len(f.compare) > 0:
		if f.room || f.sweepChanged {
			more = " --room and --sweep-changed then ask as many again or more."
		}
	case f.sweep != "" || f.metrics || f.csv || f.extrasSet && f.extras == 0:
	default:
		more = " The steps after the replays (near misses, what fired with no record, --room) may then ask as many again or more"
		if f.room {
			more += "."
		} else {
			more += "; --extras-timeout 0 skips them."
		}
	}
	fmt.Fprintf(w, "lapilli verdict: replaying the monitors asks Datadog for their metrics %d times, and for their metrics' types %d times: %s.%s --timeout has to leave all that.\n",
		n, len(metrics), about, more)
}
