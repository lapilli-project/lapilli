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
	"lapilli.dev/internal/serve"
	"lapilli.dev/internal/source"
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
var datadogSteps = []time.Duration{10 * time.Second, 20 * time.Second, 30 * time.Second, time.Minute}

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
			return fmt.Errorf("--datadog-step %s: want 10s, 20s, 30s or 60s", val)
		}
		f.dd.step = d
	}
	f.dd.other = name
	return nil
}

// validDatadog checks the --datadog flags beside the others. lapilli verdict
// makes the client here, its key files read once; lapilli serve's is made as
// it starts (datadogInto), so that lapilli preflight --offline reads none.
func (f *verdictFlags) validDatadog(serve bool) error {
	d := &f.dd
	n := 0
	for _, a := range f.alarms {
		if !isDatadogAlarms(a) {
			continue
		}
		n++
		switch site, _ := datadog.Site(a.url); {
		case d.base == "":
			return errors.New("--alarms of Datadog's monitors goes with --datadog, the same URL, and --datadog-api-key-file with --datadog-app-key-file, or --datadog-token-file")
		case site != d.base:
			return fmt.Errorf("--alarms %s: Datadog's monitors are read from --datadog's site: give the same URL", a.source)
		case n > 1:
			return fmt.Errorf("--alarms %s: one source of Datadog's monitors at most, --datadog's", a.source)
		}
	}
	switch {
	case d.base == "" && d.other != "":
		return fmt.Errorf("%s goes with --datadog", d.other)
	case d.base == "":
		return nil
	case serve && n == 0:
		return errors.New("lapilli serve replays Datadog's monitors it reads with --alarms SOURCE=URL, the same URL as --datadog's: give it, or leave --datadog out")
	case serve:
		return d.keys.OneWay()
	case n == 0 && len(f.rules) == 0 && f.rulesHistory == "":
		return errors.New("--datadog replays Datadog's monitors: give them with --rules (as Datadog's monitor API answers them, or as Terraform's JSON) or --alarms SOURCE=URL")
	case f.checkContent:
		return errors.New("--check-content doesn't go with --datadog")
	}
	return f.openDatadog()
}

// openDatadog makes --datadog's client, when it is given: what its monitors
// are read (--alarms) and replayed (withDatadog) with.
func (f *verdictFlags) openDatadog() error {
	d := &f.dd
	if d.base == "" {
		return nil
	}
	c, err := datadog.New(datadog.Options{Base: d.base, UserAgent: "lapilli/" + buildVersion(), Keys: d.keys, PerHour: d.perHour,
		MaxSamples: f.maxSamples, Transport: datadogTransport, Now: now})
	if err != nil {
		return err
	}
	d.client = c
	return nil
}

// datadogInto gives cfg the client of --datadog, one for as long as serve
// runs: its key files read now, so that one missing or not holding a key
// stops serve at its start.
func (f *verdictFlags) datadogInto(cfg *serve.Config) error {
	if err := f.openDatadog(); err != nil {
		return err
	}
	cfg.Datadog = f.dd.client
	return nil
}

func isDatadogAlarms(a alarmsFlag) bool {
	k, _ := source.AlarmsKind(a.url)
	return k == source.AlarmsDatadog
}

// alarmsAskedElsewhere counts the --alarms read and replayed through New
// Relic's or Datadog's own client, which need no --prometheus.
func (f *verdictFlags) alarmsAskedElsewhere() int {
	n := 0
	for _, a := range f.alarms {
		if k, _ := source.AlarmsKind(a.url); k == source.AlarmsNewRelic || k == source.AlarmsDatadog {
			n++
		}
	}
	return n
}

// readsOtherHistory reports whether the run asks --prometheus something
// whatever its rules: without --datadog, or beside it, such a run needs one.
func (f *verdictFlags) readsOtherHistory() bool {
	return f.dd.base == "" || f.alerts || f.anyImpact() || f.depends != "" || f.loadedRules || f.readsGrafanaRules() || f.ruler != "" || len(f.alarms) > f.alarmsAskedElsewhere()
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
					for _, q := range r.Monitor.Query.Metrics() {
						metrics[q.Metric] = true
					}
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
