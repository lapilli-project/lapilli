package hooks

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type bbEvent struct {
	Repository struct {
		UUID string `json:"uuid"`
	} `json:"repository"`
	PullRequest struct {
		Source struct {
			Repository *struct {
				UUID string `json:"uuid"`
			} `json:"repository"`
		} `json:"source"`
	} `json:"pullrequest"`
}

// Bitbucket checks a delivery of Bitbucket Cloud's webhook:
// X-Hub-Signature, "sha256=" and the hex HMAC-SHA256 of the body (another
// prefix is refused: Bitbucket says it might change). It takes
// X-Event-Key pullrequest:created and pullrequest:updated; a source
// repository other than the repository, null or missing, is Ignored.
func Bitbucket(r *http.Request, s Secret, now time.Time) (Event, error) {
	if len(s.Key) == 0 {
		return Event{}, refuse("secret")
	}
	v, ok := one(r.Header, "X-Hub-Signature")
	if !ok {
		return Event{}, refuse("signature")
	}
	want, ok := prefixed(v, "sha256=")
	if !ok {
		return Event{}, refuse("signature")
	}
	body, err := readBody(r, MaxBody)
	if err != nil {
		return Event{}, err
	}
	if !sameMAC(want, mac(s.Key, body)) {
		return Event{}, refuse("signature")
	}
	ev := Event{}
	switch r.Header.Get("X-Event-Key") {
	case "pullrequest:created", "pullrequest:updated":
	default:
		return ev, nil
	}
	var e bbEvent
	if json.Unmarshal(body, &e) != nil {
		return ev, nil
	}
	repo, ok := bracedUUID(e.Repository.UUID)
	if !ok || e.PullRequest.Source.Repository == nil {
		return ev, nil
	}
	src, ok := bracedUUID(e.PullRequest.Source.Repository.UUID)
	if !ok || src != repo {
		return ev, nil
	}
	id := deliveryID(strings.Trim(r.Header.Get("X-Request-UUID"), "{}"))
	return Event{Kind: PullRequest, Repository: repo, Delivery: id}, nil
}
