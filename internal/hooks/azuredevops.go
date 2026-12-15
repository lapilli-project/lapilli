package hooks

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"
)

type adoEvent struct {
	ID        json.RawMessage `json:"id"`
	EventType string          `json:"eventType"`
	Resource  struct {
		Repository struct {
			ID string `json:"id"`
		} `json:"repository"`
	} `json:"resource"`
}

// AzureDevOps checks a delivery of a Web Hooks subscription: basic
// authentication, Secret.Key holding USER:PASSWORD, compared before the
// body is read (no signature is offered). It takes git.pullrequest.created
// and git.pullrequest.updated. The pages read describe nothing of a fork's
// pull request, so none is dropped.
func AzureDevOps(r *http.Request, s Secret, now time.Time) (Event, error) {
	if len(s.Key) == 0 {
		return Event{}, refuse("secret")
	}
	a, ok := one(r.Header, "Authorization")
	if !ok || !sameBytes([]byte(a), []byte("Basic "+base64.StdEncoding.EncodeToString(s.Key))) {
		return Event{}, refuse("header token")
	}
	body, err := readBody(r, MaxBody)
	if err != nil {
		return Event{}, err
	}
	ev := Event{}
	var e adoEvent
	if json.Unmarshal(body, &e) != nil {
		return ev, nil
	}
	switch e.EventType {
	case "git.pullrequest.created", "git.pullrequest.updated":
	default:
		return ev, nil
	}
	repo, ok := guid(e.Resource.Repository.ID)
	if !ok {
		return ev, nil
	}
	id, _ := strID(e.ID)
	return Event{Kind: PullRequest, Repository: repo, Delivery: deliveryID(id)}, nil
}
