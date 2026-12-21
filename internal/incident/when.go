package incident

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"go.yaml.in/yaml/v3"
)

// When is a time as a file a person writes has it (incidents, pages,
// deploys, marked windows): with its zone, Z or an offset. YAML also takes
// "2026-10-28 12:01:00" and "2026-10-28" for times, and reads both in UTC:
// written by a clock in Seoul, the incident would be judged against the
// firings nine hours after it, and nothing would say so. Those are refused.
type When struct{ time.Time }

// UnmarshalYAML reads the time, its error on the file's line, among the
// others YAML found.
func (w *When) UnmarshalYAML(n *yaml.Node) error {
	t, err := TimeOf(n)
	if err != nil {
		return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: %v", n.Line, err)}}
	}
	w.Time = t
	return nil
}

// BadTimeIn finds the first entry of a list with a field named that is no
// time, or says no zone: its place, from 1, and BadTime's error; 0 and nil
// for none, or for what is no list, which is another error.
func BadTimeIn(list *yaml.Node, fields ...string) (int, error) {
	if list.Kind != yaml.SequenceNode {
		return 0, nil
	}
	for i, e := range list.Content {
		if err := BadTime(e, fields...); err != nil {
			return i + 1, err
		}
	}
	return 0, nil
}

// BadTime says which of an entry's fields named, the first in the file, is
// no time, or says no zone, and why; nil for none. A file's loader names the
// entry by it, where YAML's own error has a line for each and no name.
func BadTime(entry *yaml.Node, fields ...string) error {
	if entry.Kind == yaml.AliasNode {
		entry = entry.Alias
	}
	if entry.Kind != yaml.MappingNode {
		return nil
	}
	for j := 0; j+1 < len(entry.Content); j += 2 {
		field := entry.Content[j].Value
		if !slices.Contains(fields, field) {
			continue
		}
		if _, err := TimeOf(entry.Content[j+1]); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
	}
	return nil
}

// zoned is the end of a time that says its zone.
var zoned = regexp.MustCompile(`(Z|[+-][0-9]{2}:[0-9]{2})$`)

// TimeOf reads n as a time with its zone; none, the zero time, for a null.
// Its error quotes nothing of n but a time.
func TimeOf(n *yaml.Node) (time.Time, error) {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	var t time.Time
	if err := n.Decode(&t); err != nil {
		return time.Time{}, errors.New("want a time such as 2026-11-24T09:00:00Z (RFC 3339)")
	}
	if n.ShortTag() != "!!null" && !zoned.MatchString(n.Value) {
		return time.Time{}, fmt.Errorf("%s has no time zone: want a time with Z, for UTC, or its offset, such as 2026-11-24T09:00:00+09:00 (RFC 3339)", n.Value)
	}
	return t, nil
}
