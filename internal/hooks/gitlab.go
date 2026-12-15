package hooks

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// SigningPrefix starts GitLab's signing token; any other value is the older
// secret token.
const SigningPrefix = "whsec_"

type glEvent struct {
	ObjectKind       string `json:"object_kind"`
	ObjectAttributes struct {
		Action          string          `json:"action"`
		TargetProjectID json.RawMessage `json:"target_project_id"`
		SourceProjectID json.RawMessage `json:"source_project_id"`
	} `json:"object_attributes"`
}

// GitLab checks a merge request hook. With a signing token ("whsec_" and
// base64) the proof is webhook-signature, one or more "v1,BASE64" of which
// one must be the HMAC-SHA256, keyed by the token base64-decoded, of
// "{webhook-id}.{webhook-timestamp}.{body}", the timestamp within five
// minutes of the clock either way. With the older secret token it is
// X-Gitlab-Token, equal, checked before the body is read. It takes
// merge_request's open, reopen and update; one whose source project isn't
// its target project is Ignored.
func GitLab(r *http.Request, s Secret, now time.Time) (Event, error) {
	if len(s.Key) == 0 {
		return Event{}, refuse("secret")
	}
	var body []byte
	var err error
	id, signed := "", false
	if rest, signing := strings.CutPrefix(string(s.Key), SigningPrefix); signing {
		key, err := base64.StdEncoding.DecodeString(rest)
		if err != nil || len(key) < SecretLeast {
			return Event{}, refuse("secret")
		}
		wid, ok := one(r.Header, "Webhook-Id")
		ts, ok2 := one(r.Header, "Webhook-Timestamp")
		sigs, ok3 := one(r.Header, "Webhook-Signature")
		if !ok || !ok2 || !ok3 || wid == "" || len(wid) > 256 {
			return Event{}, refuse("signature")
		}
		if len(ts) < 1 || len(ts) > 12 || !allDigits(ts) {
			return Event{}, refuse("timestamp")
		}
		secs, err := strconv.ParseInt(ts, 10, 64)
		if err != nil || !within(now, time.Unix(secs, 0)) {
			return Event{}, refuse("timestamp")
		}
		var given [][]byte
		for _, f := range strings.Fields(sigs) {
			if len(given) == 16 {
				break
			}
			b64, ok := strings.CutPrefix(f, "v1,")
			if !ok {
				continue
			}
			b, err := base64.StdEncoding.Strict().DecodeString(b64)
			if err != nil || len(b) != sha256.Size {
				continue
			}
			given = append(given, b)
		}
		if len(given) == 0 {
			return Event{}, refuse("signature")
		}
		body, err = readBody(r, MaxBody)
		if err != nil {
			return Event{}, err
		}
		want := mac(key, []byte(wid+"."+ts+"."), body)
		okAny := false
		for _, g := range given {
			if sameMAC(g, want) {
				okAny = true
			}
		}
		if !okAny {
			return Event{}, refuse("signature")
		}
		id, signed = deliveryID(wid), true
	} else {
		tok, ok := one(r.Header, "X-Gitlab-Token")
		if !ok || !sameBytes([]byte(tok), s.Key) {
			return Event{}, refuse("header token")
		}
		body, err = readBody(r, MaxBody)
		if err != nil {
			return Event{}, err
		}
	}
	ev := Event{}
	if r.Header.Get("X-Gitlab-Event") != "Merge Request Hook" {
		return ev, nil
	}
	var e glEvent
	if json.Unmarshal(body, &e) != nil || e.ObjectKind != "merge_request" {
		return ev, nil
	}
	switch e.ObjectAttributes.Action {
	case "open", "reopen", "update":
	default:
		return ev, nil
	}
	target, ok := numID(e.ObjectAttributes.TargetProjectID)
	if !ok {
		return ev, nil
	}
	source, ok := numID(e.ObjectAttributes.SourceProjectID)
	if !ok || source != target {
		return ev, nil
	}
	return Event{Kind: PullRequest, Repository: target, Delivery: id, Signed: signed}, nil
}
