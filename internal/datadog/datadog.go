// Package datadog reads Datadog's metric history for the replay of its
// monitors (docs/design/datadog.md): POST /api/v2/query/timeseries and GET
// /api/v1/metrics/{metric_name}, on one of Datadog's own sites, with keys
// read from files.
package datadog

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
)

// sites are the Datadog sites there are, as "Getting Started with Datadog
// Sites" lists them. A new one is a line here and a release.
var sites = []string{"datadoghq.com", "us3.datadoghq.com", "us5.datadoghq.com", "datadoghq.eu", "ap1.datadoghq.com",
	"ap2.datadoghq.com", "uk1.datadoghq.com", "ddog-gov.com", "us2.ddog-gov.com"}

// Site is --datadog as the base of the API it names: https://api. and one
// of Datadog's sites, with nothing else. Keys are sent only there.
func Site(raw string) (string, error) {
	refused := func() (string, error) {
		hosts := make([]string, len(sites))
		for i, s := range sites {
			hosts[i] = "https://api." + s
		}
		// What was given isn't repeated: a URL may carry a password.
		return "", fmt.Errorf("want one of Datadog's sites: %s", strings.Join(hosts, ", "))
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		strings.Contains(raw, "#") || u.Path != "" && u.Path != "/" || u.RawPath != "" {
		return refused()
	}
	site, ok := strings.CutPrefix(u.Host, "api.")
	if !ok || !slices.Contains(sites, site) {
		return refused()
	}
	return "https://api." + site, nil
}

// Keys are the files Lapilli signs in to Datadog with: an API key and an
// application key, or an access token.
type Keys struct {
	APIKeyFile, AppKeyFile, TokenFile string
}

// OneWay reports whether the files given make one way to sign in, with none
// of them read.
func (k Keys) OneWay() error {
	switch {
	case k.TokenFile != "" && (k.APIKeyFile != "" || k.AppKeyFile != ""):
		return errors.New("--datadog-token-file is one way to sign in, --datadog-api-key-file with --datadog-app-key-file the other: give one")
	case k.TokenFile == "" && (k.APIKeyFile == "" || k.AppKeyFile == ""):
		return errors.New("--datadog needs --datadog-api-key-file and --datadog-app-key-file, or --datadog-token-file")
	}
	return nil
}

// check reports whether the files given make one way to sign in, and each
// holds a key.
func (k Keys) check() error {
	if err := k.OneWay(); err != nil {
		return err
	}
	for _, f := range []string{k.APIKeyFile, k.AppKeyFile, k.TokenFile} {
		if f != "" {
			if _, err := readKey(f); err != nil {
				return err
			}
		}
	}
	return nil
}

// sign puts the keys on req, their files read again for each request, so
// that a rotated key is picked up.
func (k Keys) sign(req *http.Request) error {
	if k.TokenFile != "" {
		t, err := readKey(k.TokenFile)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+t)
		return nil
	}
	api, err := readKey(k.APIKeyFile)
	if err != nil {
		return err
	}
	app, err := readKey(k.AppKeyFile)
	if err != nil {
		return err
	}
	// The header names as Datadog's documentation writes them.
	req.Header.Set("DD-API-KEY", api)
	req.Header.Set("DD-APPLICATION-KEY", app)
	return nil
}

// maxKey is the longest key read.
const maxKey = 512

var keyText = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]+$`)

// readKey reads a key file: one line of a key's characters. What it holds
// is never in an error.
func readKey(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxKey+3))
	if err != nil {
		return "", err
	}
	s := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if len(s) > maxKey || !keyText.MatchString(s) {
		return "", fmt.Errorf("%s: want one line holding a key, of letters, digits and ._~+/=-, %d bytes at most", path, maxKey)
	}
	return s, nil
}
