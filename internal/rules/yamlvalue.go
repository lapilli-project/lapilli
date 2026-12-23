package rules

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	"lapilli.dev/internal/jsontext"
)

// What a rule document may be, as read from a file, a ruler, a Grafana or
// a cloud: nested so deep at most, and a mapping of so many keys. yaml.v3
// decodes a mapping into Go values checking its keys for duplicates pair by
// pair, in time that grows with the square of its keys: a rule of 100,000
// label keys, a document of a MB, held a CPU for minutes. A document is
// decoded to its nodes, which yaml.v3 does in linear time, and then to Go
// values here (YAMLValue).
const (
	MaxDepth = 200
	MaxKeys  = 10000
)

// What one document may parse into, as Nodes counts it: yaml.v3 makes a
// node of each value, and a value read takes some 320 bytes of heap at
// its peak, the parser's and the nodes' (a flow list of zeros is a value
// every two bytes, some 160 times its size). A document is read at a value
// every NodeBytes bytes at most, past its first MinNodes, and MaxNodes in
// all: what it takes then is bounded by its size, at some 85 times it,
// and by MaxNodes, at some 1.9 GiB, a little more than the largest real
// one a ruler's list can be takes (64 MB of Grafana's classic rules, 5.2
// million values, 1.5 GiB). Real ones are a value every 5 to 15 bytes: a
// Grafana export's classic rule 12.5 (2.5 KB and 200 values), a rule
// file's 13.5, a terse one written in flow style 5.4, a cloud's alarms as
// JSON 5.5 to 6; 25,000 of Grafana's rules are 5 million.
const (
	NodeBytes = 4
	MinNodes  = 100000
	MaxNodes  = 6000000
)

// Nodes says whether b may parse into more values than it is read with:
// each but the first needs one of , : - [ { or a line of its own.
func Nodes(b []byte) error {
	n := 0
	for _, c := range b {
		switch c {
		case ',', ':', '-', '[', '{', '\n':
			n++
		}
	}
	switch {
	case n > MaxNodes:
		return fmt.Errorf("yaml: a document of more than %d values (%d), more than is read", MaxNodes, n)
	case n > MinNodes+len(b)/NodeBytes:
		return fmt.Errorf("yaml: a document of %d values in %d bytes, more than one every %d bytes, which is read", n, len(b), NodeBytes)
	}
	return nil
}

// YAMLValue is a YAML node as yaml.v3 decodes one into an any: a mapping
// as map[string]any (map[any]any when a key isn't a string, unless its
// keys are read as text: keysAsText), a sequence as
// []any, a scalar as yaml.v3 resolves it; merges (<<), aliases, and a key
// given twice refused, as yaml.v3 does. What aliases expand to is bounded
// as yaml.v3 bounds it, each value and each key visited counted, the keys
// a merge (<<) brings in again too: a document yaml.v3 refuses as
// excessive aliasing is refused, though one near that bound may be
// refused by one and not the other, as they count apart. It takes time
// linear in the node, and refuses one nested deeper than MaxDepth, or a
// mapping of more than MaxKeys keys.
func YAMLValue(n *yaml.Node) (any, error) { return YAMLValueContext(context.Background(), n) }

// YAMLValueContext is YAMLValue, given up when ctx ends, what aliases
// expand to counted with the rest of the input ctx says it is of
// (OneInput), or refused (NoAliases). A fault in it is an error, not a
// panic: what is read is outside input, and lapilli serve reads it in a
// loop no panic should end.
func YAMLValueContext(ctx context.Context, n *yaml.Node) (v any, err error) {
	b := inputOf(ctx)
	b.mu.Lock()
	c := &converting{ctx: ctx, in: b, none: b.none, textKeys: ctx.Value(textKeysKey{}) != nil, aliases: map[*yaml.Node]bool{}, decoded: b.decoded, aliased: b.aliased,
		written: b.written, made: b.made, size: b.size}
	b.mu.Unlock()
	c.left = b.total.left()
	decoded, aliased, written, made := c.decoded, c.aliased, c.written, c.made
	c.made0 = made
	defer func() {
		if p := recover(); p != nil {
			v, err = nil, errNode{fmt.Sprintf("a document lapilli failed to read (%v), which is a fault of lapilli's", p)}
		}
		b.mu.Lock()
		b.decoded += c.decoded - decoded
		b.aliased += c.aliased - aliased
		b.written += c.written - written
		b.made += c.made - made
		b.mu.Unlock()
		b.aliasedText(c.brought)
		if e := b.total.add(b, c.made-made, c.by); e != nil && err == nil {
			v, err = nil, e
		}
	}()
	return c.value(n, 0)
}

// input is what an input's YAML documents have decoded so far, and what of
// it came of aliases: counted together, as yaml.v3 counts one document's,
// so that what aliases expand to is bounded by the input, not by each of
// its documents (a ruler's namespaces, a stream's documents, the rule
// files a ConfigMap or an Amazon namespace holds, the files of a
// directory). none says aliases are refused.
type input struct {
	mu               sync.Mutex
	decoded, aliased int
	// written is the text of the scalars its documents' values and keys
	// are, as written; size its documents' bytes, as counted (counted);
	// made what it has made beyond them, what aliases brought in again
	// among it (madeLimit).
	written, size, made int
	none                bool
	// total is what the inputs it is read with have made (Together), nil
	// for none; brought, the text of strings aliases brought in
	// (aliasedText).
	total   *total
	brought map[*byte]bool
	// name is what it is read from, as what the inputs read with it made
	// names it (total.most): the source of a document of a namespace (a
	// ruler's, an alarm's: FromDocsContext). Other inputs have none.
	name string
}

type inputKey struct{}

// OneInput is ctx under which every YAML document read is counted as of
// one input, as one document is, unless ctx says so already.
func OneInput(ctx context.Context) context.Context {
	if _, ok := ctx.Value(inputKey{}).(*input); ok {
		return ctx
	}
	return context.WithValue(ctx, inputKey{}, &input{total: totalOf(ctx)})
}

// NoAliases is ctx under which a YAML alias (*name) is refused: what a
// ruler's API, a Grafana's export or a cloud's API writes holds none, as
// they write YAML or JSON out of what they hold, and one that does is
// hostile, its aliases expanding a few KB into GBs.
func NoAliases(ctx context.Context) context.Context {
	return context.WithValue(ctx, inputKey{}, &input{none: true, total: totalOf(ctx)})
}

type converting struct {
	ctx context.Context
	// none says an alias is refused (NoAliases); textKeys that a mapping's
	// keys are read as text (keysAsText).
	none, textKeys bool
	aliases        map[*yaml.Node]bool
	// decoded and aliased count the values and keys visited, and those
	// visited in an alias's expansion, as yaml.v3 counts them.
	decoded, aliased, inAlias int
	// written is the text of the scalars visited as written in the input;
	// made, the input's made so far, the text an alias brought in again
	// among it, judged against size, the input's bytes, when it is known
	// (madeLimit); via is the alias whose expansion is being read, the
	// outermost.
	written, made, size int
	via                 *yaml.Node
	// made0 is made when it began, and left what the inputs read with it
	// (Together) might make still then; brought, the strings it made in an
	// alias's expansion (aliasedText).
	made0, left int
	brought     []string
	// in is the input it is of, which counts what it made once it ends.
	in *input
	// anchored is how many anchors the node visited is under: one under
	// none is let go of once decoded, as no alias reads it again.
	anchored int
}

// errExcessive is a document whose aliases expand to more than yaml.v3
// allows.
var errExcessive = errNode{"document contains excessive aliasing"}

// step counts a value or a key visited, refusing the document past
// yaml.v3's bound on what aliases expand to, and looks at the context
// every 1,024 steps.
func (c *converting) step() error {
	c.decoded++
	if c.inAlias > 0 {
		c.aliased++
		// What it is held in, made again: a map's entry, a list's, an
		// interface (aliasValue), with what else the input makes.
		if err := c.make(aliasValue); err != nil {
			return err
		}
	}
	if c.aliased > 100 && c.decoded > 1000 && float64(c.aliased)/float64(c.decoded) > aliasRatio(c.decoded) {
		return errExcessive
	}
	if c.decoded%1024 == 0 {
		return c.ctx.Err()
	}
	return nil
}

// text counts a scalar's text, the value or key visited, refusing the
// input once its aliases have brought in more again than an input of its
// size may make beyond it (madeLimit), with what else it made: judged
// against the whole input's size where it is known, else against what was
// written so far. copied says it came of an alias.
func (c *converting) text(n *yaml.Node, copied bool) error {
	if !copied {
		c.written += len(n.Value)
		return nil
	}
	return c.make(len(n.Value))
}

// make counts n bytes an alias brought in again (text, step).
// A charge refused isn't counted, as it isn't made.
func (c *converting) make(n int) error {
	size := c.size
	if size == 0 {
		size = c.written
	}
	switch {
	case c.made+n > madeLimit(size):
		return &MadeError{By: c.by(), Made: c.made + n, Size: size, Limit: madeLimit(size)}
	case c.made+n-c.made0 > c.left:
		e := &MadeError{By: c.by(), Made: MaxMade - c.left + c.made + n - c.made0, Limit: MaxMade, Together: true}
		e.Most, e.MostMade = c.in.total.most(c.in.name, c.made-c.made0)
		return e
	}
	c.made += n
	return nil
}

// by names the alias whose expansion went past the bound.
func (c *converting) by() string {
	anchor, line := "", 0
	if c.via != nil {
		anchor, line = c.via.Value, c.via.Line
	}
	return fmt.Sprintf("line %d: aliases, *%.40s the last, bring in their text and values again", line, anchor)
}

// into notes an alias whose expansion is read, as text names it.
func (c *converting) into(n *yaml.Node) {
	if c.inAlias == 0 {
		c.via = n
	}
	c.inAlias++
}

// alias refuses an alias where none is read (NoAliases).
func (c *converting) alias(n *yaml.Node) error {
	if c.none {
		return errNode{fmt.Sprintf("line %d: an alias (*%.40s), which isn't read in what an API writes", n.Line, n.Value)}
	}
	return nil
}

// errNode is a YAML document that isn't one lapilli reads.
type errNode struct{ msg string }

func (e errNode) Error() string { return "yaml: " + e.msg }

// dupKey is a mapping that has a key twice: yaml.v3 refuses it too, as it
// decodes into Go values, and Prometheus doesn't load it.
type dupKey struct{ errNode }

func (c *converting) value(n *yaml.Node, depth int) (any, error) {
	if depth > MaxDepth {
		return nil, errNode{fmt.Sprintf("line %d: nested more than %d deep", n.Line, MaxDepth)}
	}
	if err := c.step(); err != nil {
		return nil, err
	}
	if n.Anchor != "" {
		c.anchored++
		defer func() { c.anchored-- }()
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return nil, nil
		}
		return c.value(n.Content[0], depth+1)
	case yaml.AliasNode:
		if err := c.alias(n); err != nil {
			return nil, err
		}
		if c.aliases[n] {
			return nil, errNode{fmt.Sprintf("anchor '%s' value contains itself", n.Value)}
		}
		if n.Alias == nil {
			return nil, errNode{fmt.Sprintf("unknown anchor '%s' referenced", n.Value)}
		}
		c.aliases[n] = true
		c.into(n)
		v, err := c.value(n.Alias, depth+1)
		c.inAlias--
		delete(c.aliases, n)
		return v, err
	case yaml.ScalarNode:
		if err := c.text(n, c.inAlias > 0); err != nil {
			return nil, err
		}
		v, err := scalar(n)
		if s, ok := v.(string); ok && c.inAlias > 0 && len(s) >= 2 {
			c.brought = append(c.brought, s)
		}
		return v, err
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for i, e := range n.Content {
			v, err := c.value(e, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			c.letGo(n, i)
		}
		return out, nil
	case yaml.MappingNode:
		return c.mapping(n, depth)
	case 0:
		if n.IsZero() {
			return nil, nil
		}
	}
	return nil, errNode{fmt.Sprintf("cannot decode node with unknown kind %d", n.Kind)}
}

// scalar is a scalar as yaml.v3 resolves it: a string (as the parser
// tags one, quoted or plain) as it is written, a null untagged as nil,
// anything else as yaml.v3 itself decodes it.
func scalar(n *yaml.Node) (any, error) {
	switch {
	case n.Tag == "!!str":
		return n.Value, nil
	case n.Tag == "!!null" && n.Style&yaml.TaggedStyle == 0:
		return nil, nil
	}
	var v any
	if err := n.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// letGo lets go of a node's i'th child once it is decoded, so that the
// tree, some 20 times what it decodes to, goes as the values come: not
// under an anchor, or in an alias's expansion, which read it again.
func (c *converting) letGo(n *yaml.Node, i int) {
	if c.anchored == 0 && c.inAlias == 0 {
		n.Content[i] = nil
	}
}

// keysRead, when set, is told of each mapping converted and how many keys
// it has: the tests count them (TestYAMLManyKeys), each mapping's keys
// read once, into a map, not compared with each other as yaml.v3's own
// decoding does.
var keysRead func(n int)

// mapping is a mapping as yaml.v3 decodes one into an any.
func (c *converting) mapping(n *yaml.Node, depth int) (any, error) {
	if keysRead != nil {
		keysRead(len(n.Content) / 2)
	}
	if len(n.Content)/2 > MaxKeys {
		return nil, errNode{fmt.Sprintf("line %d: a mapping of more than %d keys", n.Line, MaxKeys)}
	}
	strs := true
	for i := 0; i+1 < len(n.Content) && !c.textKeys; i += 2 {
		if t := n.Content[i].ShortTag(); t != "!!str" && t != "!!merge" {
			strs = false
			break
		}
	}
	m := &mapOut{}
	if strs {
		m.s = make(map[string]any, len(n.Content)/2)
	} else {
		m.g = make(map[any]any, len(n.Content)/2)
	}
	if err := c.fill(n, m, nil, depth); err != nil {
		return nil, err
	}
	if strs {
		return m.s, nil
	}
	return m.g, nil
}

// mapOut is the map a mapping, and those merged into it, are decoded into.
type mapOut struct {
	s map[string]any
	g map[any]any
}

// key is a key node's value as the map holds it: in a string map, the
// text of the scalar it is or stands for, as yaml.v3 decodes a key into a
// string.
func (m *mapOut) key(k *yaml.Node, c *converting, depth int) (any, error) {
	if k.Kind == yaml.AliasNode {
		if err := c.alias(k); err != nil {
			return nil, err
		}
	}
	target := k
	for i := 0; target.Kind == yaml.AliasNode && target.Alias != nil && i <= MaxDepth; i++ {
		target = target.Alias
	}
	if target.Kind != yaml.ScalarNode {
		return nil, errNode{fmt.Sprintf("line %d: invalid map key: a key that isn't a scalar, which isn't read", k.Line)}
	}
	if m.s != nil {
		if k.Kind == yaml.AliasNode && c.inAlias == 0 {
			c.via = k
		}
		if err := c.text(target, c.inAlias > 0 || k.Kind == yaml.AliasNode); err != nil {
			return nil, err
		}
		if c.textKeys {
			return keyText(target, k.Line)
		}
		// A null key into a mapping of text keys, as a merged mapping's
		// can be (<<: [{~}]): yaml.v3 can't make it text and leaves the
		// pair out.
		if target.ShortTag() == "!!null" {
			return nil, errNullKey
		}
		return target.Value, nil
	}
	return c.value(k, depth+1)
}

// errNullKey is a pair yaml.v3 leaves out of a mapping of text keys: its key
// is null (mapOut.key).
var errNullKey = errors.New("a null key, left out")

// textKeysKey is on a ctx under which YAMLValue reads a mapping's keys as
// text (keysAsText).
type textKeysKey struct{}

// keysAsText is ctx under which YAMLValue reads every mapping's keys as
// text, as Prometheus decodes a rule file's keys into its strings, rather
// than as yaml.v3 decodes them into an any: a key 0, true, 1.5 or a date
// as it is written, a !!binary one as the text it decodes to. A key that
// isn't a scalar, a null one (which Prometheus passes over and Kubernetes
// refuses), one of any other tag (a local !x), and two keys of one text (a
// !!binary key and the text it decodes to) are refused, naming the line.
// The rules readers read so: a mapping one of whose keys wasn't a string
// was a map[any]any, which no rule is read from, so a ConfigMap's data
// with a key 0 hid every rule file in it, a rule file whose groups key was
// !!binary hid its rules, and labels with a key true lost every label,
// unsaid. YAMLValue without it decodes as yaml.v3 does.
func keysAsText(ctx context.Context) context.Context {
	return context.WithValue(ctx, textKeysKey{}, true)
}

// keyText is a scalar key's text, as keysAsText reads it, line the key's.
func keyText(n *yaml.Node, line int) (string, error) {
	if t, ok := scalarText(n); ok {
		return t, nil
	}
	switch n.ShortTag() {
	case "!!null":
		return "", errNode{fmt.Sprintf("line %d: a key that is null, which Prometheus passes over and Kubernetes refuses", line)}
	case "!!binary":
		return "", errNode{fmt.Sprintf("line %d: a !!binary key that isn't base64", line)}
	}
	return "", errNode{fmt.Sprintf("line %d: a key tagged %.40s, which isn't read: a key is read as text, untagged or of YAML's own tags", line, n.Tag)}
}

// scalarText is a scalar's text as Prometheus decodes a key into a
// string: as written, for one untagged or tagged as YAML's own (!!str,
// !!int, !!bool, !!float, !!timestamp); a !!binary one, the text it
// decodes to. ok is false for a null, any other tag, or a !!binary that
// isn't base64.
func scalarText(n *yaml.Node) (string, bool) {
	switch n.ShortTag() {
	case "!!str", "!!int", "!!bool", "!!float", "!!timestamp":
		return n.Value, true
	case "!!binary":
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(n.Value), ""))
		return string(b), err == nil
	}
	return "", false
}

func (m *mapOut) set(k, v any) {
	if m.s != nil {
		m.s[k.(string)] = v
		return
	}
	m.g[k] = v
}

// keyOf is a key node as yaml.v3 tells keys given twice apart.
type keyOf struct {
	kind  yaml.Kind
	value string
}

// fill decodes the pairs of a mapping into m, those of merged mappings
// (<<) after its own; merged, when merging, is the keys set already, which
// a merged mapping doesn't set again.
func (c *converting) fill(n *yaml.Node, m *mapOut, merged map[any]bool, depth int) error {
	seen := make(map[keyOf]int, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		id := keyOf{k.Kind, k.Value}
		if line, ok := seen[id]; ok {
			return dupKey{errNode{fmt.Sprintf("unmarshal errors:\n  line %d: mapping key %#v already defined at line %d", k.Line, k.Value, line)}}
		}
		seen[id] = k.Line
	}
	// A mapping's own keys, which a merge (<<) into it doesn't set, are
	// kept as they are read: read again, what they count would be counted
	// again, and one refused then left out, the merge's value set in its
	// place.
	var own map[any]bool
	if merged == nil && slices.ContainsFunc(n.Content, func(k *yaml.Node) bool { return k != nil && isMerge(k) }) {
		own = map[any]bool{}
	}
	var merge *yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if isMerge(k) {
			merge = v
			continue
		}
		if err := c.step(); err != nil {
			return err
		}
		key, err := m.key(k, c, depth)
		if errors.Is(err, errNullKey) {
			continue
		}
		if err != nil {
			return err
		}
		if c.textKeys && merged == nil {
			// Two keys written apart, one text: an alias of a key and the
			// key, a !!binary key and what it decodes to. yaml.v3 tells
			// keys apart as written, so Prometheus loads it, the last one
			// set: refused as Lapilli's own reader refuses (unread), said,
			// not a key given twice, a file that doesn't read. Only the
			// mapping's own keys are set so far.
			if _, twice := m.s[key.(string)]; twice {
				return errNode{fmt.Sprintf("line %d: mapping key %.80q already defined, by a key written otherwise (an alias, !!binary), which isn't read", k.Line, key)}
			}
		}
		if own != nil {
			own[key] = true
		}
		if merged != nil {
			if merged[key] {
				continue
			}
			merged[key] = true
		}
		val, err := c.value(v, depth+1)
		if err != nil {
			return err
		}
		m.set(key, val)
		c.letGo(n, i+1)
	}
	if merge == nil {
		return nil
	}
	if merged == nil {
		merged = own
	}
	into := func(x *yaml.Node) error {
		mapping := x
		if x.Kind == yaml.AliasNode {
			mapping = x.Alias
		}
		if mapping == nil || mapping.Kind != yaml.MappingNode {
			return errNode{"map merge requires map or sequence of maps as the value"}
		}
		if x.Kind == yaml.AliasNode {
			if err := c.alias(x); err != nil {
				return err
			}
			if c.aliases[x] {
				return errNode{fmt.Sprintf("anchor '%s' value contains itself", x.Value)}
			}
			c.aliases[x] = true
			c.into(x)
			defer func() { c.inAlias--; delete(c.aliases, x) }()
		}
		// A merge's mapping written in place under an anchor (<<: &m
		// {...}) is read by an alias after it: not let go of, as one
		// value reads is.
		if mapping.Anchor != "" {
			c.anchored++
			defer func() { c.anchored-- }()
		}
		if len(mapping.Content)/2 > MaxKeys {
			return errNode{fmt.Sprintf("line %d: a mapping of more than %d keys", mapping.Line, MaxKeys)}
		}
		if depth+1 > MaxDepth {
			return errNode{fmt.Sprintf("line %d: nested more than %d deep", mapping.Line, MaxDepth)}
		}
		return c.fill(mapping, m, merged, depth+1)
	}
	switch merge.Kind {
	case yaml.MappingNode, yaml.AliasNode:
		return into(merge)
	case yaml.SequenceNode:
		// So too a merge's list written in place under an anchor (<<: &s
		// [...]).
		if merge.Anchor != "" {
			c.anchored++
			defer func() { c.anchored-- }()
		}
		for _, x := range merge.Content {
			if err := into(x); err != nil {
				return err
			}
		}
		return nil
	}
	return errNode{"map merge requires map or sequence of maps as the value"}
}

// isMerge is yaml.v3's: a key << untagged, or tagged a merge.
func isMerge(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Value == "<<" && (n.Tag == "" || n.Tag == "!" || n.Tag == "!!merge" || n.Tag == "tag:yaml.org,2002:merge")
}

// aliasRatio is how much of what a document decodes to may come of its
// aliases, as yaml.v3 allows: 99% of a small document, 10% of a large one.
func aliasRatio(decoded int) float64 {
	const low, high = 400000, 4000000
	switch {
	case decoded <= low:
		return 0.99
	case decoded >= high:
		return 0.10
	}
	return 0.99 - 0.89*(float64(decoded-low)/float64(high-low))
}

// DecodeYAML is the YAML documents in data as yaml.v3 decodes each into
// an any, decoded to their nodes and then to values (YAMLValue): in time
// linear in data, a document of more values than Nodes allows refused,
// what aliases expand to counted for them all (OneInput), given up when
// ctx ends.
func DecodeYAML(ctx context.Context, data []byte) ([]any, error) {
	data = jsontext.ForYAML(data)
	if err := Nodes(data); err != nil {
		return nil, err
	}
	ctx = counted(OneInput(ctx), len(data))
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var out []any
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var n yaml.Node
		err := dec.Decode(&n)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		v, err := YAMLValueContext(ctx, &n)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
}

// UnmarshalYAML is the first YAML document in data as yaml.Unmarshal
// decodes it into an any, in time linear in data (DecodeYAML).
func UnmarshalYAML(data []byte) (any, error) {
	data = jsontext.ForYAML(data)
	if err := Nodes(data); err != nil {
		return nil, err
	}
	var n yaml.Node
	if err := yaml.Unmarshal(data, &n); err != nil {
		return nil, err
	}
	return YAMLValueContext(counted(OneInput(context.Background()), len(data)), &n)
}
