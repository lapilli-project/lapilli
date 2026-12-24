package rules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// terraformType is the Terraform resource a Grafana rule group is managed
// as, in the Grafana provider.
const terraformType = "grafana_rule_group"

// monitorType is the resource a Datadog monitor is managed as, in the
// Datadog provider.
const monitorType = "datadog_monitor"

// terraformDepth is how many modules deep a module tree is read: Terraform
// writes none near it.
const terraformDepth = 64

// isTerraform reports whether doc is the JSON `terraform show -json` writes
// of a plan (planned_values) or of a state (values): an object with a
// format_version and a root_module in one of them.
func isTerraform(doc map[string]any) bool {
	if doc["format_version"] == nil {
		return false
	}
	for _, k := range []string{"planned_values", "values"} {
		if v, ok := doc[k].(map[string]any); ok {
			if _, ok := v["root_module"].(map[string]any); ok {
				return true
			}
		}
	}
	return false
}

// terraformRead reports whether a resource of type typ is read: a Grafana
// rule group, and, with a New Relic (WithNewRelic), a NRQL condition.
func terraformRead(ctx context.Context, typ string) bool {
	_, nr := newRelicOf(ctx)
	return typ == terraformType || nr && typ == newRelicType
}

// TerraformRulesOnly gives doc back as it is unless it is the JSON
// `terraform show -json` writes of a plan or a state, in which case it gives
// the same document holding only what is read of it: the format_version
// and, under planned_values and values, a root_module whose resources are
// the managed grafana_rule_group ones (each as its address, mode, type,
// name, index and values) and whose child modules, each with its address,
// are kept the same way. Terraform writes every resource's values, the
// sensitive ones among them, which nothing else of the plan is kept for.
// datadog_monitor resources aren't kept: it is for lapilli serve, which
// doesn't replay monitors yet.
func TerraformRulesOnly(doc []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	var top map[string]any
	if err := dec.Decode(&top); err != nil || !isTerraform(top) {
		return doc, nil
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("Terraform's JSON is one document, and nothing after it")
	}
	out := map[string]any{"format_version": top["format_version"]}
	for _, k := range []string{"planned_values", "values"} {
		v, _ := top[k].(map[string]any)
		root, ok := v["root_module"].(map[string]any)
		if !ok {
			continue
		}
		// Without a New Relic: serve, which this is for, has none.
		kept, err := terraformKeep(context.Background(), root, 0)
		if err != nil {
			return nil, err
		}
		out[k] = map[string]any{"root_module": kept}
	}
	return json.Marshal(out)
}

// terraformKeep is a module as TerraformRulesOnly keeps it.
func terraformKeep(ctx context.Context, m map[string]any, depth int) (map[string]any, error) {
	res := []any{}
	for _, r := range list(m["resources"]) {
		rm, _ := r.(map[string]any)
		if str(rm["mode"]) != "managed" || !terraformRead(ctx, str(rm["type"])) {
			continue
		}
		k := map[string]any{"values": rm["values"]}
		for _, f := range []string{"address", "mode", "type", "name", "index"} {
			if v, ok := rm[f]; ok {
				k[f] = v
			}
		}
		res = append(res, k)
	}
	out := map[string]any{"resources": res}
	if a, ok := m["address"]; ok {
		out["address"] = a
	}
	kids := list(m["child_modules"])
	if depth >= terraformDepth && len(kids) > 0 {
		return nil, fmt.Errorf("Terraform's JSON: modules nested more than %d deep", terraformDepth)
	}
	if kids != nil {
		keptKids := []any{}
		for _, c := range kids {
			cm, _ := c.(map[string]any)
			k, err := terraformKeep(ctx, cm, depth+1)
			if err != nil {
				return nil, err
			}
			keptKids = append(keptKids, k)
		}
		out["child_modules"] = keptKids
	}
	return out, nil
}

// terraformRules reads the grafana_rule_group resources of Terraform's JSON
// (a saved plan's, or a state's), and, with a New Relic, its
// newrelic_nrql_alert_condition resources (newRelicFromTerraform); each
// grafana_rule_group as the Grafana alerting provisioning file it would
// write, so that its rules are read as a Grafana file's are, and, where ctx
// asks (WithMonitors), the datadog_monitor ones, each as the monitor the API
// would answer. Where they came from is each rule's Address.
//
// A plan has the values the resources will have (planned_values): a
// resource the plan destroys isn't among them, and so isn't read, which
// is right, as it won't be there. A value Terraform can't know before it
// applies (a folder_uid taken from a folder made in the same plan, a rule's
// uid) is left out of the JSON, and so is empty here.
func terraformRules(ctx context.Context, doc map[string]any, rec *[]Recording) ([]Rule, bool, error) {
	top, _ := doc["planned_values"].(map[string]any)
	if _, ok := top["root_module"].(map[string]any); !ok {
		top, _ = doc["values"].(map[string]any)
	}
	root, _ := top["root_module"].(map[string]any)
	var out []Rule
	found := false
	monitors := readsMonitors(ctx)
	var unknown map[string][]string
	if monitors {
		unknown = unknownValues(doc)
	}
	conditions := 0
	var walk func(m map[string]any, depth int) error
	walk = func(m map[string]any, depth int) error {
		for _, r := range list(m["resources"]) {
			rm, _ := r.(map[string]any)
			if monitors && str(rm["mode"]) == "managed" && str(rm["type"]) == monitorType {
				addr := str(rm["address"])
				if addr == "" {
					addr = monitorType + "." + str(rm["name"])
				}
				values, _ := rm["values"].(map[string]any)
				found = true
				out = append(out, terraformMonitor(addr, values, unknown[addr]))
				continue
			}
			typ := str(rm["type"])
			if str(rm["mode"]) != "managed" || !terraformRead(ctx, typ) {
				continue
			}
			addr := str(rm["address"])
			if addr == "" {
				addr = typ + "." + str(rm["name"])
			}
			values, _ := rm["values"].(map[string]any)
			if typ == newRelicType {
				account, _ := newRelicOf(ctx)
				if conditions++; conditions > nrMaxConditions {
					return fmt.Errorf("Terraform's JSON: more than %d NRQL conditions", nrMaxConditions)
				}
				rs := newRelicRules(newRelicFromTerraform(values), account)
				for i := range rs {
					rs[i].Address = addr
				}
				found = true
				out = append(out, rs...)
				continue
			}
			g, err := terraformGroup(addr, values)
			if err != nil {
				return err
			}
			b, err := json.Marshal(map[string]any{"apiVersion": 1, "groups": []any{g}})
			if err != nil {
				return fmt.Errorf("%s: %w", addr, err)
			}
			// The file it would be, charged as what rules make of the input.
			if err := inputOf(ctx).charge(len(b), func() string {
				return fmt.Sprintf("%s, written as a Grafana provisioning file, %d bytes", addr, len(b))
			}); err != nil {
				return err
			}
			var n yaml.Node
			if err := yaml.NewDecoder(bytes.NewReader(b)).Decode(&n); err != nil {
				return fmt.Errorf("%s: %w", addr, err)
			}
			prov, err := YAMLValueContext(ctx, &n)
			if err != nil {
				return fmt.Errorf("%s: %w", addr, err)
			}
			pm, _ := prov.(map[string]any)
			rs, err := grafana(ctx, pm, rec)
			if err != nil {
				return fmt.Errorf("%s: %w", addr, err)
			}
			for i := range rs {
				rs[i].Address = addr
			}
			found = true
			out = append(out, rs...)
		}
		kids := list(m["child_modules"])
		if depth >= terraformDepth && len(kids) > 0 {
			return fmt.Errorf("Terraform's JSON: modules nested more than %d deep", terraformDepth)
		}
		for _, c := range kids {
			cm, _ := c.(map[string]any)
			if err := walk(cm, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, 0); err != nil {
		return nil, true, err
	}
	TellConditionsApart(out)
	return out, found, nil
}

// replayKeys are the datadog_monitor attributes a replay reads, which a
// plan that doesn't know one refuses.
var replayKeys = []string{"type", "query", "draft_status", "monitor_thresholds", "evaluation_delay", "new_group_delay", "new_host_delay",
	"no_data_timeframe", "notify_no_data", "on_missing_data", "require_full_window", "timeout_h", "notify_by", "scheduling_options", "variables"}

// unknownValues are, of each datadog_monitor a plan changes, by address,
// the attributes a replay reads that are unknown until it is applied. Each
// attribute is listed once, however many changes name the address: every
// monitor of the address says each of them.
func unknownValues(doc map[string]any) map[string][]string {
	out := map[string][]string{}
	for _, c := range list(doc["resource_changes"]) {
		cm, _ := c.(map[string]any)
		if str(cm["type"]) != monitorType {
			continue
		}
		change, _ := cm["change"].(map[string]any)
		after, _ := change["after_unknown"].(map[string]any)
		for _, k := range replayKeys {
			addr := str(cm["address"])
			if anyTrue(after[k], 0) && !slices.Contains(out[addr], k) {
				out[addr] = append(out[addr], k)
			}
		}
	}
	return out
}

// anyTrue reports whether v is true or holds true somewhere, as
// after_unknown marks an unknown value.
func anyTrue(v any, depth int) bool {
	if depth > terraformDepth {
		return true
	}
	switch x := v.(type) {
	case bool:
		return x
	case []any:
		return slices.ContainsFunc(x, func(e any) bool { return anyTrue(e, depth+1) })
	case map[string]any:
		for _, e := range x {
			if anyTrue(e, depth+1) {
				return true
			}
		}
	}
	return false
}

// terraformMonitor is a datadog_monitor's values as a rule, as the monitor
// the API would answer for them.
func terraformMonitor(addr string, v map[string]any, unknown []string) Rule {
	options := map[string]any{"thresholds": first(v["monitor_thresholds"]), "scheduling_options": first(v["scheduling_options"])}
	for _, k := range []string{"evaluation_delay", "new_host_delay", "no_data_timeframe", "notify_no_data", "on_missing_data", "require_full_window",
		"timeout_h", "notify_by", "variables"} {
		options[k] = v[k]
	}
	// The provider's new_group_delay overrides new_host_delay only when it
	// isn't 0, and a state writes 0 for one not set.
	if n, ok := monitorInt(v["new_group_delay"]); ok && n != 0 {
		options["new_group_delay"] = v["new_group_delay"]
	}
	doc := map[string]any{"options": options}
	for _, k := range []string{"id", "name", "type", "query", "message", "priority", "tags", "draft_status"} {
		doc[k] = v[k]
	}
	r := monitorRule(doc, addr, unknown)
	if r.Monitor.Composite == nil && v["require_full_window"] == nil && !slices.Contains(unknown, "require_full_window") {
		missing := "Terraform's JSON doesn't give require_full_window, whose default differs between the API (false) and the provider (true)"
		if r.Unsupported != "" {
			missing = r.Unsupported + "; " + missing
		}
		r.Unsupported = missing
	}
	return r
}

// escaped is s as a Grafana provisioning file writes it where the file's
// reader takes $$ for a $ (provisioned): Terraform's values are as they are
// in Grafana, not as a file writes them.
func escaped(s string) string { return strings.ReplaceAll(s, "$", "$$") }

// put sets m[k] to v unless v is empty or null, as Terraform leaves an
// attribute it has no value for.
func put(m map[string]any, k string, v any) {
	switch x := v.(type) {
	case nil:
		return
	case string:
		if x == "" {
			return
		}
	case []any:
		if len(x) == 0 {
			return
		}
	case map[string]any:
		if len(x) == 0 {
			return
		}
	}
	m[k] = v
}

// escapedMap is a map of strings with each value escaped.
func escapedMap(v any) map[string]any {
	in, _ := v.(map[string]any)
	out := map[string]any{}
	for k, x := range in {
		if s, ok := x.(string); ok {
			out[k] = escaped(s)
		}
	}
	return out
}

// first is the one block of a Terraform block list that holds at most one.
func first(v any) map[string]any {
	l := list(v)
	if len(l) == 0 {
		return nil
	}
	m, _ := l[0].(map[string]any)
	return m
}

// terraformGroup is a grafana_rule_group's values, v, as a group of a
// Grafana provisioning file. Its blocks are lists of objects.
func terraformGroup(addr string, v map[string]any) (map[string]any, error) {
	g := map[string]any{}
	put(g, "orgId", str(v["org_id"]))
	put(g, "name", escaped(str(v["name"])))
	put(g, "folder", escaped(str(v["folder_uid"])))
	if s, ok := toFloat(v["interval_seconds"]); ok && s > 0 {
		g["interval"] = fmt.Sprintf("%ds", int64(s))
	}
	rules := []any{}
	for _, r := range list(v["rule"]) {
		rm, _ := r.(map[string]any)
		title := str(rm["name"])
		rule := map[string]any{}
		put(rule, "uid", escaped(str(rm["uid"])))
		put(rule, "title", escaped(title))
		put(rule, "condition", escaped(str(rm["condition"])))
		put(rule, "for", escaped(str(rm["for"])))
		put(rule, "keepFiringFor", escaped(str(rm["keep_firing_for"])))
		put(rule, "noDataState", escaped(str(rm["no_data_state"])))
		put(rule, "execErrState", escaped(str(rm["exec_err_state"])))
		put(rule, "labels", escapedMap(rm["labels"]))
		put(rule, "annotations", rm["annotations"])
		if p, ok := rm["is_paused"].(bool); ok && p {
			rule["isPaused"] = true
		}
		if n, ok := toFloat(rm["missing_series_evals_to_resolve"]); ok && n > 0 {
			rule["missing_series_evals_to_resolve"] = int64(n)
		}
		if ns := first(rm["notification_settings"]); ns != nil {
			set := map[string]any{}
			put(set, "receiver", escaped(str(ns["contact_point"])))
			for from, to := range map[string]string{"group_by": "group_by", "mute_timings": "mute_time_intervals", "active_timings": "active_time_intervals"} {
				var l []any
				for _, x := range list(ns[from]) {
					l = append(l, escaped(str(x)))
				}
				put(set, to, l)
			}
			for _, k := range []string{"group_wait", "group_interval", "repeat_interval"} {
				put(set, k, escaped(str(ns[k])))
			}
			put(rule, "notification_settings", set)
		}
		if rec := first(rm["record"]); rec != nil {
			put(rule, "record", map[string]any{"metric": escaped(str(rec["metric"])), "from": escaped(str(rec["from"])),
				"targetDatasourceUid": escaped(str(rec["target_datasource_uid"]))})
		}
		data := []any{}
		for _, d := range list(rm["data"]) {
			dm, _ := d.(map[string]any)
			ref := str(dm["ref_id"])
			q := map[string]any{}
			put(q, "refId", escaped(ref))
			put(q, "datasourceUid", escaped(str(dm["datasource_uid"])))
			put(q, "queryType", escaped(str(dm["query_type"])))
			if t := first(dm["relative_time_range"]); t != nil {
				q["relativeTimeRange"] = map[string]any{"from": t["from"], "to": t["to"]}
			}
			if s := str(dm["model"]); s != "" {
				dec := json.NewDecoder(strings.NewReader(s))
				dec.UseNumber()
				var model any
				if err := dec.Decode(&model); err != nil {
					return nil, fmt.Errorf("%s: rule %q: query %q: its model isn't JSON: %w", addr, title, ref, err)
				}
				if dec.More() {
					return nil, fmt.Errorf("%s: rule %q: query %q: its model isn't one JSON value", addr, title, ref)
				}
				q["model"] = model
			}
			data = append(data, q)
		}
		rule["data"] = data
		rules = append(rules, rule)
	}
	g["rules"] = rules
	return g, nil
}
