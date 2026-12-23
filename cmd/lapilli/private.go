package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"unicode"

	"lapilli.dev/internal/egress"
	"lapilli.dev/internal/source"
)

// A private CA (--ca-file) and Basic authentication (--prometheus-user and
// its kind).

// maxBundle is the most a --ca-file may be: a system's whole bundle is
// some 250 KB.
const maxBundle = 4 << 20

// readBundle reads --ca-file, and checks it holds certificates.
func readBundle(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxBundle+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxBundle {
		return nil, errors.New("it is over 4 MB: not a CA's bundle")
	}
	if _, err := egress.Bundle(b); err != nil {
		return nil, err
	}
	return b, nil
}

// trustCA trusts --ca-file's certificates, before any request is made.
func (f *verdictFlags) trustCA() error {
	if f.caBundle == nil {
		return nil
	}
	if err := egress.Trust(f.caBundle); err != nil {
		return fmt.Errorf("--ca-file: %w", err)
	}
	return nil
}

// userName checks a user of Basic authentication, which a ":" would end.
func userName(flag, name string) error {
	if name == "" || strings.Contains(name, ":") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s %q: want a user name, not empty, with no \":\" and no control character", flag, name)
	}
	return nil
}

// hasUserinfo reports whether a URL signs in by itself.
func hasUserinfo(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.User != nil
}

// validUsers checks --prometheus-user, --loki-user and --ruler-user: each
// with its token's file, which the checks of the token files hold to the
// servers that take one (no --auth, no cloud's ruler), and not beside
// userinfo in the URL.
func (f *verdictFlags) validUsers() error {
	switch {
	case f.promUser != "" && f.tokenFile == "":
		return errors.New("--prometheus-user goes with --prometheus-token-file: the token is its password")
	case f.lokiUser != "" && f.lokiTk == "":
		return errors.New("--loki-user goes with --loki-token-file: the token is its password")
	case f.rulerUser != "" && f.rulerTk == "":
		return errors.New("--ruler-user goes with --ruler-token-file: the token is its password")
	case f.promUser != "" && (f.auth != "" || f.gcpProj != ""):
		return errors.New("--prometheus-user doesn't go with --auth or --google-project: the cloud's credentials sign in")
	case f.promUser != "" && hasUserinfo(f.promURL):
		return errors.New("--prometheus-user and user:password in --prometheus's URL are two ways to sign in: give one")
	case f.rulerUser != "" && (hasUserinfo(f.ruler) || source.AlertmanagerURL(f.amConfig) && hasUserinfo(f.amConfig)):
		return errors.New("--ruler-user and user:password in --ruler's or --alertmanager-config's URL are two ways to sign in: give one")
	}
	return nil
}
