package serve

import (
	"context"
	"time"

	"lapilli.dev/internal/source"
)

// How long a read of the Grafana's version is waited for: with the rules
// each time they are read, and at start, in the background.
const (
	fingerprintEach  = time.Minute
	fingerprintStart = 10 * time.Second
)

// readFingerprint reads the version of the Grafana the rules are read from
// (its frontend settings), within wait, and keeps whether it restarts a
// rule's alerts as 13.4 and later do (rules.Rule.FingerprintFrom134). A
// read that fails leaves what was known. It is asked where the rules are
// read and at start, and nowhere a page or a replay asks.
func (s *Server) readFingerprint(ctx context.Context, wait time.Duration) {
	if s.cfg.Grafana == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	v, err := source.GrafanaVersion(ctx, s.cfg.Grafana, s.cfg.GrafanaToken, "lapilli/"+s.cfg.Version)
	if err != nil {
		return
	}
	g := &s.grafanaPrint
	g.mu.Lock()
	defer g.mu.Unlock()
	g.known, g.from = true, source.Fingerprint134(v)
}

// fingerprint134 says whether the rules replayed take the fingerprint of
// Grafana 13.4 and later: the Grafana's version as it was read last, from
// memory, never from the network. One replay takes one kind for every
// version of the rules in it: versions of different kinds would restart
// each other's alerts. Not known, it is the one before 13.4. The ledger
// doesn't keep which Grafana a version was read from, so edits made before
// an upgrade to 13.4 are replayed as 13.4 carries them.
func (s *Server) fingerprint134() bool {
	g := &s.grafanaPrint
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.known && g.from
}
