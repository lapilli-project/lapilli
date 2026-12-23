// Package report sends a verdict on: its metrics to a Pushgateway, its text
// to a chat's incoming webhook; and what lapilli serve tells of, to a
// webhook, signed when it is given a key.
package report

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/egress"
	"lapilli.dev/internal/verdict"
)

// Push puts the verdict's metrics on a Pushgateway, in place of what
// the last run put in the same group: job lapilli, unless the URL names a
// group itself (http://pushgateway:9091/metrics/job/lapilli/instance/shop), as
// it should when more than one lapilli pushes there.
func Push(ctx context.Context, base string, rep *verdict.Report, now time.Time) error {
	var b bytes.Buffer
	if err := verdict.Prometheus(&b, rep, now); err != nil {
		return err
	}
	u := strings.TrimRight(base, "/")
	if !strings.Contains(u, "/metrics/job/") {
		u += "/metrics/job/lapilli"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, &b)
	if err != nil {
		return fmt.Errorf("--push: %w", err)
	}
	req.Header.Set("Content-Type", "text/plain; version=0.0.4")
	return send(req, "the Pushgateway")
}

// Webhook posts body, as JSON, to the URL in file, with key as its
// Idempotency-Key. The URL is a secret, as a Slack webhook's is: read from
// a file, never shown. With keyFile, the post is signed with the key in it,
// at the time at (Sign), read for each post so that it can be rotated.
func Webhook(ctx context.Context, file string, body []byte, key, keyFile string, at time.Time) error {
	return WebhookFrom(ctx, file, "--notify-webhook-file", body, key, keyFile, "--notify-webhook-secret-file", at)
}

// WebhookFrom is Webhook to the URL in file, which flag named, signed with
// the key in keyFile, which keyFlag named: its errors say the flag, never
// the URL or the key.
func WebhookFrom(ctx context.Context, file, flag string, body []byte, key, keyFile, keyFlag string, at time.Time) error {
	hook, err := secretURL(file, flag)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: the file should hold a URL", flag)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "lapilli")
	req.Header.Set("Idempotency-Key", key)
	if keyFile != "" {
		// Never sent unsigned: a key that can't be read fails the post,
		// which is tried again.
		k, err := SigningKey(keyFile, keyFlag)
		if err != nil {
			return err
		}
		Sign(req.Header, k, body, at)
	}
	return send(req, "the webhook")
}

// SigningKeyLeast is how long a webhook's signing key is, in bytes, at
// least: as long as the HMAC-SHA256 it keys.
const SigningKeyLeast = 32

// SigningKey is the key in a file that a webhook's posts are signed with:
// what it holds, less one line break at its end (a file written with echo
// has one), 32 bytes at least. Its errors say flag, the flag that named the
// file (--notify-webhook-secret-file, or --webhook-dest-secret-file NAME), and
// never hold the key.
func SigningKey(file, flag string) ([]byte, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", flag, err)
	}
	k := TrimKey(b)
	if len(k) < SigningKeyLeast {
		return nil, fmt.Errorf("%s: want a key of %d bytes at least, not %d", flag, SigningKeyLeast, len(k))
	}
	return k, nil
}

// TrimKey is a key file's bytes less one line break at their end, \n or
// \r\n: the rest, spaces and all, is the key.
func TrimKey(b []byte) []byte {
	if k, ok := bytes.CutSuffix(b, []byte("\n")); ok {
		k, _ = bytes.CutSuffix(k, []byte("\r"))
		return k
	}
	return b
}

// Sign signs a post to a webhook, so that whoever takes it can tell it came
// from whoever holds key, as it was sent: X-Lapilli-Timestamp is at, in
// Unix seconds, and X-Lapilli-Signature is sha256= and the HMAC-SHA256,
// with key, of the timestamp, a dot and body, the bytes sent, in lowercase
// hex. Each try is signed again, at its own time.
func Sign(h http.Header, key, body []byte, at time.Time) {
	ts := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	h.Set("X-Lapilli-Timestamp", ts)
	h.Set("X-Lapilli-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
}

// secretURL reads an http or https URL from a file.
func secretURL(file, flag string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("%s: %w", flag, err)
	}
	hook := strings.TrimSpace(string(b))
	u, err := url.Parse(hook)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("%s: the file should hold a URL", flag)
	}
	return hook, nil
}

// client doesn't follow redirects: Go would turn a POST into a GET, and
// send the webhook's secret URL along as the Referer.
var client = &http.Client{
	Transport:     egress.Wrap(nil),
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func send(req *http.Request, to string) error {
	resp, err := client.Do(req)
	if err != nil {
		// The error names the URL, which for a webhook is the secret.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("sending to %s: %w", to, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		// Read past what is said, so that no header's value echoed
		// (--header-file) is cut in two before it is taken out.
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<17))
		msg := egress.Redact(string(b))
		msg = strings.ToValidUTF8(msg[:min(len(msg), 200)], "")
		return fmt.Errorf("sending to %s: HTTP %d: %s", to, resp.StatusCode, verdict.Clean(strings.TrimSpace(msg)))
	}
	return nil
}
