package hooks

import (
	"encoding/json"
	"net/http"
	"time"
)

type gtEvent struct {
	Action     string `json:"action"`
	Repository struct {
		ID json.RawMessage `json:"id"`
	} `json:"repository"`
	PullRequest struct {
		Head struct {
			Repo *struct {
				ID json.RawMessage `json:"id"`
			} `json:"repo"`
		} `json:"head"`
	} `json:"pull_request"`
}

// Gitea checks a delivery of Gitea's webhook, and Forgejo's: the hex
// HMAC-SHA256 of the body, with no prefix, in X-Gitea-Signature and
// X-Forgejo-Signature, at least one present and every one present right.
// With Secret.Authorization, the Authorization header is checked first,
// before the body is read. It takes pull_request and pull_request_sync
// (named by X-Gitea-Event-Type, else X-Gitea-Event) with the action opened,
// reopened, edited or synchronized; a head whose repository isn't the
// repository, null or missing, is Ignored.
func Gitea(r *http.Request, s Secret, now time.Time) (Event, error) {
	if len(s.Key) == 0 {
		return Event{}, refuse("secret")
	}
	if s.Authorization != nil {
		a, ok := one(r.Header, "Authorization")
		if !ok || !sameBytes([]byte(a), s.Authorization) {
			return Event{}, refuse("header token")
		}
	}
	var sigs [][]byte
	for _, name := range []string{"X-Gitea-Signature", "X-Forgejo-Signature"} {
		vs := r.Header.Values(name)
		if len(vs) == 0 {
			continue
		}
		if len(vs) != 1 {
			return Event{}, refuse("signature")
		}
		b, ok := lowerHex(vs[0], 32)
		if !ok {
			return Event{}, refuse("signature")
		}
		sigs = append(sigs, b)
	}
	if len(sigs) == 0 {
		return Event{}, refuse("signature")
	}
	body, err := readBody(r, MaxBody)
	if err != nil {
		return Event{}, err
	}
	want := mac(s.Key, body)
	for _, g := range sigs {
		if !sameMAC(g, want) {
			return Event{}, refuse("signature")
		}
	}
	ev := Event{}
	kind := r.Header.Get("X-Gitea-Event-Type")
	if kind == "" {
		kind = r.Header.Get("X-Gitea-Event")
	}
	if kind != "pull_request" && kind != "pull_request_sync" {
		return ev, nil
	}
	var e gtEvent
	if json.Unmarshal(body, &e) != nil {
		return ev, nil
	}
	switch e.Action {
	case "opened", "reopened", "edited", "synchronized":
	default:
		return ev, nil
	}
	repo, ok := numID(e.Repository.ID)
	if !ok || e.PullRequest.Head.Repo == nil {
		return ev, nil
	}
	head, ok := numID(e.PullRequest.Head.Repo.ID)
	if !ok || head != repo {
		return ev, nil
	}
	return Event{Kind: PullRequest, Repository: repo, Delivery: deliveryID(r.Header.Get("X-Gitea-Delivery"))}, nil
}
