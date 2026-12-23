package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode"

	"lapilli.dev/internal/egress"
	"lapilli.dev/internal/source"
)

// A private CA (--ca-file), Basic authentication (--prometheus-user and its
// kind), a client certificate (--client-cert-file) and headers of the
// user's own (--header-file).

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

// setPrivate trusts --ca-file's certificates, and sets the client
// certificate and the headers, before any request is made.
func (f *verdictFlags) setPrivate() error {
	if f.caBundle != nil || f.clientCert != "" {
		if err := egress.Private(f.caBundle, f.clientCert, f.clientKey); err != nil {
			flag := "--ca-file"
			if f.caBundle == nil {
				flag = "--client-cert-file"
			}
			return fmt.Errorf("%s: %w", flag, err)
		}
	}
	if f.headers != nil {
		return egress.SetHeaders(f.headers)
	}
	return nil
}

// headerName is a header's name (RFC 9110's token).
var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// taken are the headers --header-file may not set, and why.
var taken = map[string]string{
	"authorization": "the token files' flags set it", "x-scope-orgid": "the tenant flags set it",
	"dd-api-key": "the key files' flags set it", "dd-application-key": "the key files' flags set it", "api-key": "the key files' flags set it",
	"host": "", "content-length": "", "content-type": "", "content-encoding": "", "accept": "", "accept-encoding": "",
	"user-agent": "", "transfer-encoding": "", "connection": "", "upgrade": "", "te": "", "trailer": "",
}

// headerFile reads one --header-file URL=NAME=FILE. No error holds the URL,
// which may carry a secret: its origin alone.
func headerFile(val string) (egress.Header, error) {
	var none egress.Header
	want := errors.New("--header-file: want URL=NAME=FILE, URL a server's origin such as https://prometheus.example.com, with no query")
	raw, rest, ok := strings.Cut(val, "=")
	name, file, ok2 := strings.Cut(rest, "=")
	if !ok || !ok2 || file == "" || strings.Contains(raw, "?") {
		return none, want
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https":
		return none, want
	case u.User != nil:
		return none, errors.New("--header-file: URL takes no user nor password: give the server's origin alone")
	case !headerName.MatchString(name):
		return none, fmt.Errorf("--header-file for %s: the part after the first = isn't a header's name", egress.Origin(u))
	}
	low := strings.ToLower(name)
	why, no := taken[low]
	switch {
	case strings.HasPrefix(low, "proxy-"):
		no, why = true, "it is a proxy's"
	case strings.HasPrefix(low, "x-amz-"):
		no, why = true, "AWS's signature covers these"
	}
	if no {
		if why == "" {
			why = "lapilli or HTTP sets it"
		}
		return none, fmt.Errorf("--header-file: %s can't be set: %s", name, why)
	}
	return egress.Header{Origin: egress.Origin(u), Name: name, File: file}, nil
}

// validPrivate checks the client certificate's flags go together, and each
// --header-file is of a server a flag names; more are URL flags serve alone
// has.
func (f *verdictFlags) validPrivate(more ...string) error {
	if (f.clientCert == "") != (f.clientKey == "") {
		return errors.New("--client-cert-file and --client-key-file go together: give both")
	}
	if len(f.headers) == 0 {
		return nil
	}
	urls := append(more, f.promURL, f.loki, f.ruler, f.grafana, f.checkGrafana, f.newrelic, f.dd.base, f.push)
	if source.AlertmanagerURL(f.amConfig) {
		urls = append(urls, f.amConfig)
	}
	for _, a := range f.alarms {
		urls = append(urls, a.url)
	}
	named := map[string]bool{}
	for _, raw := range urls {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			named[egress.Origin(u)] = true
		}
	}
	for _, h := range f.headers {
		if !named[h.Origin] {
			return fmt.Errorf("--header-file: no flag names a server at %s, so %s would never be sent: give the origin of --prometheus, --loki or another URL flag", h.Origin, h.Name)
		}
	}
	return nil
}

// readPrivate reads the client certificate's and the headers' files once,
// to refuse at start what can't be sent.
func (f *verdictFlags) readPrivate() error {
	if f.clientCert != "" {
		if _, err := egress.Pair(f.clientCert, f.clientKey); err != nil {
			return fmt.Errorf("--client-cert-file and --client-key-file: %w", err)
		}
	}
	if f.headers != nil {
		return egress.CheckHeaders(f.headers)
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
