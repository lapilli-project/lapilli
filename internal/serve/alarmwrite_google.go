package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
)

// googleWriter writes Google Cloud Monitoring's alerting policies.
type googleWriter struct{}

func (googleWriter) identity(c *Config) string { return c.ChangesGoogleServiceAccount }

func (googleWriter) keptTags(m map[string]any) map[string]string {
	out := map[string]string{}
	flatInto(out, m["userLabels"], "")
	return out
}

func (googleWriter) offered(_ context.Context, _ *source.Alarms, _ map[string]any, u apiUnit, kind string) (string, error) {
	policy := kind == ledger.KindSays || kind == ledger.KindDisable || kind == ledger.KindDelete
	if policy && rules.AlarmConditions(u.Raw, "google") != 1 {
		return noPathConditions, nil
	}
	return "", nil
}

func (googleWriter) saysFiring() bool { return false }

func (googleWriter) request(ctx context.Context, t alarmTarget, a *source.Alarms, p ledger.Proposal, u apiUnit, doc []byte, writes source.Creds) (alarmSend, error) {
	method, at, body, err := googleRequest(a, u, doc)
	if err != nil {
		return alarmSend{}, err
	}
	if method == http.MethodPost {
		// A policy made again has a new name: refused when one of its
		// display name is there again.
		if why, err := t.googleAgain(ctx, a, doc); err != nil {
			return alarmSend{}, err
		} else if why != "" {
			return alarmSend{}, refusal{why}
		}
	}
	send := func(ctx context.Context) (int, []byte, error) {
		code, _, out, err := a.Call(ctx, method, at, body, nil, writes, source.UnitLimit)
		if err == nil && method == http.MethodPost && code == http.StatusOK {
			t.madeAs(ctx, p, a, doc, out)
		}
		return code, out, err
	}
	return alarmSend{send: send, ok: []int{http.StatusOK}, readAgain: true}, nil
}

func (googleWriter) tells(m map[string]any) []string {
	var out []string
	for _, x := range list(m["notificationChannels"]) {
		if s, _ := x.(string); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// conditionName: a change to how a policy fires is to one of its
// conditions, named.
func (googleWriter) conditionName(unit []byte, r rules.Rule) string {
	return rules.GoogleConditionName(unit, r)
}

// readBack reads back the alarm a change was sent to. A Google policy
// made again has a new name, kept on the proposal from the create's answer
// (madeAs); one whose answer was lost is found by what it holds, and only
// when one policy alone holds it.
func (googleWriter) readBack(ctx context.Context, t alarmTarget, a *source.Alarms, p ledger.Proposal, e rules.Edit) (apiUnit, error) {
	added := p.Kind == ledger.KindAdd
	var u apiUnit
	var err error
	if added {
		// Its source names no policy: it is read back by the name the
		// create answered with, or found by what it holds.
		u = apiUnit{Gone: true, ns: a.Source}
	} else if u, err = t.unit(ctx, p.Source, e); err != nil || !u.Gone || p.Kind != ledger.KindUndo || p.BeforeHash != "" {
		return u, err
	}
	if q, err := t.s.l.ProposalByID(ctx, p.ID); err == nil {
		p = q // the name the create answered, kept since
	}
	if m, err := decodeTree([]byte(p.Document)); err == nil {
		if name := str(m["name"]); name != p.Source && a.OwnsID(name) == nil {
			return t.unit(ctx, name, e)
		}
	}
	_, docs, err := a.Read(ctx)
	if err != nil {
		return u, err
	}
	want, err := rules.AlarmShape([]byte(p.Document), "google")
	if err != nil {
		return u, err
	}
	var found []string
	for _, d := range docs {
		if got, err := rules.AlarmShape(d.Data, "google"); err == nil && got == want {
			found = append(found, d.Source)
		} else if added && rules.AlarmName(d.Data, "google") == rules.AlarmName([]byte(p.Document), "google") {
			// A policy added is found by its display name, which no other
			// had when it was made (googleAgain).
			found = append(found, d.Source)
		}
	}
	switch len(found) {
	case 0:
		return u, nil
	case 1:
		return t.unit(ctx, found[0], e)
	}
	return u, errTwoAlike
}

// errTwoAlike is a Google policy made again whose create's answer was
// lost, found twice, alike: which is Lapilli's isn't known (twoAlikeNote).
var errTwoAlike = errors.New("more than one policy holds what was made again, and which is Lapilli's isn't known")

// twoAlikeNote is why such a change stays applying, and what a person does.
const twoAlikeNote = "made again, but the cloud's answer was lost, and two policies alike are in the project: which is Lapilli's isn't known. " +
	"Delete the one not wanted in the console, and it is read back; or close it, saying you settled them there"

// googleAgain is why a deleted Google policy isn't made again: one of its
// display name is there, as a person may have made it in the console
// meanwhile. One holding what it held has its display name too.
func (t alarmTarget) googleAgain(ctx context.Context, a *source.Alarms, doc []byte) (string, error) {
	_, docs, err := a.Read(ctx)
	if err != nil {
		return "", err
	}
	name := rules.AlarmName(doc, "google")
	for _, d := range docs {
		if rules.AlarmName(d.Data, "google") == name {
			return "a policy of its display name is in the project again, which making it again would double: undo it in the console", nil
		}
	}
	return "", nil
}

// madeAs keeps on an undo the name of the Google policy it made again, as
// the create answered it, so it is read back there.
func (t alarmTarget) madeAs(ctx context.Context, p ledger.Proposal, a *source.Alarms, doc, answer []byte) {
	ans, err := decodeTree(answer)
	name := str(ans["name"])
	if err != nil || a.OwnsID(name) != nil {
		return
	}
	m, err := decodeTree(doc)
	if err != nil {
		return
	}
	m["name"] = name
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	if out, err := rules.CanonJSON(b); err == nil {
		t.s.l.Move(ctx, p.ID, []string{ledger.StateApplying}, ledger.StateApplying, ledger.Proposer,
			ledger.Step{Document: string(out), DocHash: p.DocHash, Diff: p.Diff})
	}
}

func (googleWriter) offer(*placeOffer, []rules.Doc) bool { return true }

func (googleWriter) readsByName() bool { return false }

// says: its documentation's subject, content and link.
func (googleWriter) says() []string { return []string{"summary", "description", "runbook_url"} }

func (googleWriter) takesFor(a rules.Added) error {
	if !rules.AlarmFor(source.AlarmsRulesCloud(source.AlarmsGoogle), a.For) {
		return bad(errAlarmForGoogle)
	}
	return nil
}

func (googleWriter) document(_ context.Context, a *source.Alarms, b *addBuilt) (map[string]any, error) {
	i := strings.Index(a.URL, "/v3/")
	if i < 0 {
		return nil, errNoPlace
	}
	// No policy has this name: Google names one as it makes it, and
	// it is read back by the name it answers with (madeAs).
	b.source = strings.TrimSuffix(a.URL[i+len("/v3/"):], "/") + "/lapilli-added"
	pq := map[string]any{"query": b.added.Expr, "duration": fmt.Sprintf("%ds", int64(b.added.For/time.Second)), "alertRule": b.added.Alert}
	if len(b.added.Labels) > 0 {
		pq["labels"] = b.added.Labels
	}
	doc := map[string]any{"displayName": b.added.Alert, "combiner": "OR", "enabled": true,
		"conditions": []any{map[string]any{"displayName": b.added.Alert, "conditionPrometheusQueryLanguage": pq}}}
	if len(b.added.Annotations) > 0 {
		d := map[string]any{"mimeType": "text/markdown"}
		if v := b.added.Annotations["summary"]; v != "" {
			d["subject"] = v
		}
		if v := b.added.Annotations["description"]; v != "" {
			d["content"] = v
		}
		if v := b.added.Annotations["runbook_url"]; v != "" {
			d["links"] = []any{map[string]any{"displayName": "Runbook", "url": v}}
		}
		doc["documentation"] = d
	}
	if len(b.place.Tells) > 0 {
		doc["notificationChannels"] = slices.Clone(b.place.Tells)
	}
	if b.added.KeepFiringFor > 0 {
		return nil, bad("a Google Cloud policy closes its alerts itself: leave keep_firing_for out")
	}
	return doc, nil
}

// googleFields are the fields of a policy a change writes, named in
// updateMask.
var googleFields = []string{"documentation", "conditions", "enabled"}

// googleRequest is the request that makes a Google policy read as doc: a
// DELETE; a create of the policy, made again, with a new name and its
// conditions named anew; otherwise a patch of the fields changed, named in
// updateMask, whose empty mask would replace the whole policy and is never
// sent.
func googleRequest(a *source.Alarms, u apiUnit, doc []byte) (string, string, []byte, error) {
	base := strings.TrimSuffix(a.URL, "/")
	host, err := url.Parse(base)
	if err != nil {
		return "", "", nil, refusal{err.Error()}
	}
	at := host.Scheme + "://" + host.Host + "/v3/" + u.alarm.ID
	if len(doc) == 0 {
		return http.MethodDelete, at, nil, nil
	}
	after, err := decodeTree(doc)
	if err != nil {
		return "", "", nil, refusal{"the policy as it is to be isn't JSON"}
	}
	if u.Gone {
		m := maps.Clone(after)
		for _, k := range []string{"name", "creationRecord", "mutationRecord"} {
			delete(m, k)
		}
		for _, c := range list(m["conditions"]) {
			if cm, _ := c.(map[string]any); cm != nil {
				delete(cm, "name")
			}
		}
		b, err := json.Marshal(m)
		return http.MethodPost, base, b, err
	}
	before, err := decodeTree(u.Raw)
	if err != nil {
		return "", "", nil, refusal{"the policy as read isn't JSON"}
	}
	var mask []string
	body := map[string]any{}
	for _, f := range googleFields {
		if !reflect.DeepEqual(before[f], after[f]) {
			mask = append(mask, f)
			if v, ok := after[f]; ok {
				body[f] = v
			}
		}
	}
	for k := range after {
		if !slices.Contains(googleFields, k) && !reflect.DeepEqual(before[k], after[k]) {
			return "", "", nil, refusal{"the change writes a field of the policy Lapilli doesn't change: " + k}
		}
	}
	if len(mask) == 0 {
		return "", "", nil, refusal{"the change writes nothing to the policy"}
	}
	b, err := json.Marshal(body)
	return http.MethodPatch, at + "?" + url.Values{"updateMask": {strings.Join(mask, ",")}}.Encode(), b, err
}
