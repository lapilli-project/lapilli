// Package hooks is what lapilli hooks, the doorbell, is made of: each code
// host's proof of a delivery and the kinds it takes, the set of
// repositories to wake that GET /wakes answers, the watch's file of
// repositories, and the chat command (docs/design/hooks.md).
//
// Nothing here connects anywhere: it reads requests, files and the clock it
// is given, and writes what it is asked to answer. A delivery's body is
// believed only for the repository's id (and a fork's mark, to drop it);
// the round a wake starts reads the host as any round does.
package hooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// Kind is what a verified delivery was.
type Kind int

const (
	Ignored     Kind = iota // verified, not taken
	PullRequest             // opened, pushed, reopened or retargeted
	MergeGroup              // GitHub's merge_group, checks_requested
)

// Event is what a verified delivery said.
type Event struct {
	Kind       Kind
	Repository string // the id in the watch's form; empty when Ignored
	Delivery   string // the host's delivery id, for the log, or empty
	// Signed is whether a proof covers Delivery. Only GitLab's signing
	// token does ("webhook-id" is in what is signed); every other host's id
	// is a header (or, Azure DevOps', a body field) that its proof, a
	// signature over the body or a header token, doesn't cover, so a
	// replayed delivery can carry any id of the charset: the log says it
	// under another key, as the sender's claim.
	Signed bool
}

// DeliveryKey is the key a delivery's id is logged under: "delivery" where
// a proof covers it, "delivery_header" where it is the sender's claim.
func (e Event) DeliveryKey() string {
	if e.Signed {
		return "delivery"
	}
	return "delivery_header"
}

// Refused is a delivery or a chat request not verified: 401, its Reason
// logged and never answered. A Reason is one of a few fixed words, so that
// a log can count them.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return "not verified: " + r.Reason }

func refuse(reason string) error { return &Refused{Reason: reason} }

// Secret is what --secret-file and --authorization-file hold.
type Secret struct {
	Key           []byte
	Authorization []byte // gitea's, or nil
}

// A host's check: a header's proof before r.Body is read; r.Body as the
// caller bounded it (http.MaxBytesReader); now, the clock. A body past
// MaxBody is never read whole, whatever the caller bounded.
type Check func(r *http.Request, s Secret, now time.Time) (Event, error)

const (
	// MaxBody is the most a delivery's body is read to, 1 MiB.
	MaxBody = 1 << 20
	// MaxChatBody is the most a chat request's body is read to, 64 KiB.
	MaxChatBody = 64 << 10
	// SecretLeast and SecretMost bound what a secret file holds.
	SecretLeast = 32
	SecretMost  = 4 << 10
	// MattermostLeast is the least a Mattermost command's token holds: its
	// tokens are 26 characters (model.NewId, a zbase32 of a UUID).
	MattermostLeast = 26
	// Skew is how far a signed timestamp may be from the clock, either way.
	Skew = 5 * time.Minute
)

// CheckOf is --host's check, or nil.
func CheckOf(host string) Check {
	switch host {
	case "github":
		return GitHub
	case "gitlab":
		return GitLab
	case "gitea":
		return Gitea
	case "bitbucket":
		return Bitbucket
	case "azure-devops":
		return AzureDevOps
	}
	return nil
}

// Hosts are the values --host takes.
var Hosts = []string{"github", "gitlab", "gitea", "bitbucket", "azure-devops"}

// readBody reads the request's body, to most bytes. A body past it gives
// the *http.MaxBytesError, which the caller answers with 413.
func readBody(r *http.Request, most int64) ([]byte, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	return io.ReadAll(http.MaxBytesReader(nil, r.Body, most))
}

// TooLarge is whether err is a body past its bound.
func TooLarge(err error) bool {
	var m *http.MaxBytesError
	return errors.As(err, &m)
}

// digest compares in constant time whatever the lengths.
func sameBytes(a, b []byte) bool {
	x, y := sha256.Sum256(a), sha256.Sum256(b)
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

// one is the header's only value; false for none or more than one.
func one(h http.Header, name string) (string, bool) {
	v := h.Values(name)
	if len(v) != 1 {
		return "", false
	}
	return v[0], true
}

// lowerHex is the bytes of s, which must be 2*n characters of 0-9a-f.
func lowerHex(s string, n int) ([]byte, bool) {
	if len(s) != 2*n {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return nil, false
		}
	}
	b, err := hex.DecodeString(s)
	return b, err == nil
}

func mac(key []byte, parts ...[]byte) []byte {
	h := hmac.New(sha256.New, key)
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// prefixed reads "PREFIX" + 64 hex characters of a SHA-256 HMAC.
func prefixed(v, prefix string) ([]byte, bool) {
	rest, ok := strings.CutPrefix(v, prefix)
	if !ok {
		return nil, false
	}
	return lowerHex(rest, sha256.Size)
}

// deliveryID is the host's delivery id as the log may say it: 64
// characters of [0-9A-Za-z_-] at most, else nothing. GitLab's webhook-id
// (msg_ and its id) has the underscore.
func deliveryID(s string) string {
	if s == "" || len(s) > 64 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '-' && c != '_' {
			return ""
		}
	}
	return s
}

// numID is an id a JSON number written as digits, 1 to 20 of them, no
// leading zero, as the watch keeps one.
func numID(raw json.RawMessage) (string, bool) {
	if len(raw) < 1 || len(raw) > 20 || raw[0] == '0' {
		return "", false
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return string(raw), true
}

// strID is an id a JSON string, as the caller's form takes it.
func strID(raw json.RawMessage) (string, bool) {
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// bracedUUID is a Bitbucket UUID: braces kept, lowercased, 1 to 64 of
// [0-9a-f-] between them.
func bracedUUID(s string) (string, bool) {
	if len(s) < 3 || len(s) > 66 || s[0] != '{' || s[len(s)-1] != '}' {
		return "", false
	}
	s = strings.ToLower(s)
	for i := 1; i < len(s)-1; i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') && c != '-' {
			return "", false
		}
	}
	return s, true
}

// guid is an Azure DevOps id: 36 characters of [0-9a-f-], lowercased.
func guid(s string) (string, bool) {
	if len(s) != 36 {
		return "", false
	}
	s = strings.ToLower(s)
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') && c != '-' {
			return "", false
		}
	}
	return s, true
}

// ValidID is whether id is written in one of the forms /wakes answers.
func ValidID(id string) bool {
	switch {
	case len(id) >= 1 && len(id) <= 20 && allDigits(id):
		return true
	case len(id) >= 3 && len(id) <= 66 && id[0] == '{' && id[len(id)-1] == '}':
		_, ok := bracedUUID(id)
		return ok && id == strings.ToLower(id)
	case len(id) == 36:
		g, ok := guid(id)
		return ok && g == id
	}
	return false
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

func within(now, t time.Time) bool {
	d := now.Sub(t)
	if d < 0 {
		d = -d
	}
	return d <= Skew
}

// sameMAC compares two MACs in constant time.
func sameMAC(a, b []byte) bool { return hmac.Equal(a, b) }
