package serve

import (
	"context"
	"time"

	"lapilli.dev/internal/source"
)

// fingerprintRetry is how long after a read of the Grafana's version that
// failed it is asked again, while no read has succeeded.
const fingerprintRetry = time.Minute

// readFingerprint reads the version of the Grafana the rules are read from
// (its frontend settings), and keeps whether it restarts a rule's alerts
// as 13.4 and later do (rules.Rule.FingerprintFrom134). A read that fails
// leaves what was known.
func (s *Server) readFingerprint(ctx context.Context) {
	if s.cfg.Grafana == "" {
		return
	}
	v, err := source.GrafanaVersion(ctx, s.cfg.Grafana, s.cfg.GrafanaToken, "lapilli/"+s.cfg.Version)
	g := &s.grafanaPrint
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tried = s.now()
	if err == nil {
		g.known, g.from = true, source.Fingerprint134(v)
	}
}

// fingerprint134 says whether the rules replayed take the fingerprint of
// Grafana 13.4 and later: the Grafana's version as it was read last (at
// each read of the rules), asked here the first time, and again after
// fingerprintRetry while it hasn't been read. One replay takes one kind
// for every version of the rules in it: versions of different kinds
// would restart each other's alerts. Not known, it is the one before 13.4.
// The ledger doesn't keep which Grafana a version was read from, so edits
// made before an upgrade to 13.4 are replayed as 13.4 carries them.
func (s *Server) fingerprint134(ctx context.Context) bool {
	if s.cfg.Grafana == "" {
		return false
	}
	g := &s.grafanaPrint
	g.mu.Lock()
	ask := !g.known && s.now().Sub(g.tried) >= fingerprintRetry
	g.mu.Unlock()
	if ask {
		s.readFingerprint(ctx)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.known && g.from
}
