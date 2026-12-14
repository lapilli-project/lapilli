package hooks

import (
	"encoding/json"
	"net/http"
	"time"
)

type ghEvent struct {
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

// GitHub checks a delivery of a GitHub App's webhook or a repository's:
// X-Hub-Signature-256, "sha256=" and the hex HMAC-SHA256 of the body (the
// legacy SHA-1 header is never taken). It takes pull_request's opened,
// reopened, synchronize, edited and ready_for_review, and merge_group's
// checks_requested; a pull request from a fork, or whose head's repository
// is null or missing, is Ignored.
func GitHub(r *http.Request, s Secret, now time.Time) (Event, error) {
	if len(s.Key) == 0 {
		return Event{}, refuse("secret")
	}
	v, ok := one(r.Header, "X-Hub-Signature-256")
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
	id := deliveryID(r.Header.Get("X-GitHub-Delivery"))
	var e ghEvent
	if json.Unmarshal(body, &e) != nil {
		return ev, nil
	}
	repo, ok := numID(e.Repository.ID)
	if !ok {
		return ev, nil
	}
	switch r.Header.Get("X-GitHub-Event") {
	case "pull_request":
		switch e.Action {
		case "opened", "reopened", "synchronize", "edited", "ready_for_review":
		default:
			return ev, nil
		}
		if e.PullRequest.Head.Repo == nil {
			return ev, nil
		}
		head, ok := numID(e.PullRequest.Head.Repo.ID)
		if !ok || head != repo {
			return ev, nil
		}
		return Event{Kind: PullRequest, Repository: repo, Delivery: id}, nil
	case "merge_group":
		if e.Action == "checks_requested" {
			return Event{Kind: MergeGroup, Repository: repo, Delivery: id}, nil
		}
	}
	return ev, nil
}
