package verdict

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"sync/atomic"
	"time"

	"lapilli.dev/internal/incident"
)

// Named impact signals (docs/design/signals.md): several expressions that
// each return something while users are hurt in one way, each with its own
// "for", the labels its windows are matched on, and from when it keeps the
// record; and rule entries, which say which rules are judged against which
// signals' windows, and on which labels. With none, an impact signal has no
// name, and judges as it always has (Options.ImpactFrom).

// The bounds of what judges by signals: eight signals, each matched on 16
// labels at most; 64 rule entries, each with 16 labels and 8 signals at
// most; and, of what a signal has returned (Seen), 1,000 values a label and
// 256 KB a signal, past which it is taken to have returned every value of
// that label.
const (
	MaxSignals        = 8
	MaxSignalMatch    = 16
	MaxRuleEntries    = 64
	MaxEntryLabels    = 16
	MaxEntrySignals   = 8
	MaxSeenValues     = 1000
	MaxSeenBytes      = 256 << 10
	MaxSignalNameSize = 32
	// LeadBound is the longest lead a signal or a rule entry may give of
	// its own (docs/design/judging.md, item 1): from 0 to a day.
	LeadBound = 24 * time.Hour
)

// SignalName is what a signal may be named: a lowercase letter, then
// lowercase letters, digits, - and _, 32 bytes at most; safe in an
// incident's id, a URL and a label's value.
var SignalName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Signal is a named impact signal, as it judges and as a report says it
// (Settings.ImpactSignals).
type Signal struct {
	Name string `json:"name"`
	// For is how long a series returns something before it is a window.
	For time.Duration `json:"for_ns"`
	// Match are the labels a firing must agree with its windows on: nil
	// for the match in effect (Options.Match), empty for none.
	Match []string `json:"match"`
	// Record says whether reading it all along keeps the record: false for
	// one that says only that users weren't hurt in one way, such as
	// payments failing, not that nothing was.
	Record bool `json:"record"`
	// Lead, when not nil, is how long before one of its windows' start a
	// firing still catches it, for every rule judged against it, in place
	// of Options.Lead (docs/design/judging.md, item 1): from 0 to
	// LeadBound. Nil follows Options.Lead.
	Lead *time.Duration `json:"lead_ns,omitempty"`
	// Start is from when it keeps the record: where it was first read,
	// with data, or later, where the data of every selector it reads
	// begins. Zero for never: a selector it reads has no data.
	Start time.Time `json:"start,omitzero"`
	// Seen is what its series returned, for the labels it is matched on.
	Seen *Seen `json:"-"`
	// Bit is, in lapilli serve, its bit in the signals an alert is tied
	// to, as the ledger keeps them (SignalBits): from 0 to 7.
	Bit int `json:"-"`
}

// matchOr is the labels it is matched on: its own, or else those in effect.
func (s Signal) matchOr(inEffect []string) []string {
	if s.Match != nil {
		return s.Match
	}
	return inEffect
}

// MatchOr is the labels a signal's windows are matched on: its own, or
// else those in effect.
func (s Signal) MatchOr(inEffect []string) []string { return s.matchOr(inEffect) }

// Seen is what a signal's series have returned, for each label its windows
// are matched on: the values each label had, or every value, once past
// MaxSeenValues or MaxSeenBytes, or once a series returned something
// without that label, which, as Agree has it, any firing's value agrees
// with.
type Seen struct {
	values map[string]map[string]bool
	all    map[string]bool
	bytes  int
}

// NewSeen is what a signal has returned before any series: nothing, of the
// labels named.
func NewSeen(labels []string) *Seen {
	s := &Seen{values: map[string]map[string]bool{}, all: map[string]bool{}}
	for _, l := range labels {
		s.values[l] = map[string]bool{}
	}
	return s
}

// Add keeps what a series that returned something had, of the labels
// named; it reports whether s changed.
func (s *Seen) Add(labels map[string]string) bool {
	changed := false
	for _, l := range slices.Sorted(maps.Keys(s.values)) {
		if s.all[l] {
			continue
		}
		v, ok := labels[l]
		switch {
		case s.values[l][v]:
		case !ok:
			s.every(l)
			changed = true
		default:
			changed = s.add(l, v) || changed
		}
	}
	return changed
}

// every takes the signal to have returned every value of a label, and lets
// the values kept of it go.
func (s *Seen) every(l string) {
	s.all[l] = true
	for x := range s.values[l] {
		s.bytes -= len(l) + len(x)
	}
	s.values[l] = nil
}

// Ties reports whether a firing with labels could have been seen by the
// signal, by the labels named: for each that it has, its value is one a
// series had, or the signal is taken to have returned every value. A label
// the firing hasn't ties it, as in Agree. Nil, nothing was kept of what it
// returned, and it is taken to have returned everything.
func (s *Seen) Ties(labels map[string]string, names []string) bool {
	if s == nil {
		return true
	}
	for _, l := range names {
		v, ok := labels[l]
		if !ok || s.all[l] {
			continue
		}
		vs, kept := s.values[l]
		if !kept {
			continue // not a label it kept: nothing known of it
		}
		if !vs[v] {
			return false
		}
	}
	return true
}

// Bytes is how much of what it returned is kept, as MaxSeenBytes counts it.
func (s *Seen) Bytes() int { return s.bytes }

// seenJSON is a Seen as lapilli serve keeps it: each label's values, the
// labels taken to have every value apart.
type seenJSON struct {
	Values map[string][]string `json:"values"`
	All    []string            `json:"all,omitempty"`
}

// MarshalJSON keeps what a signal has returned, its values in order.
func (s *Seen) MarshalJSON() ([]byte, error) {
	out := seenJSON{Values: map[string][]string{}}
	for l, vs := range s.values {
		if s.all[l] {
			out.All = append(out.All, l)
			continue
		}
		out.Values[l] = append([]string{}, slices.Sorted(maps.Keys(vs))...)
	}
	slices.Sort(out.All)
	return json.Marshal(out)
}

// UnmarshalJSON reads what MarshalJSON kept, held to the same bounds.
func (s *Seen) UnmarshalJSON(b []byte) error {
	var in seenJSON
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	labels := slices.Concat(slices.Collect(maps.Keys(in.Values)), in.All)
	*s = *NewSeen(labels)
	for _, l := range in.All {
		s.every(l)
	}
	for l, vs := range in.Values {
		for _, v := range vs {
			s.add(l, v)
		}
	}
	return nil
}

// Labels are the labels a Seen keeps values of, in order.
func (s *Seen) Labels() []string { return slices.Sorted(maps.Keys(s.values)) }

// For reports whether s is kept of the labels named, and of no others.
func (s *Seen) For(labels []string) bool {
	if s == nil || len(s.values) != len(labels) {
		return false
	}
	for _, l := range labels {
		if _, ok := s.values[l]; !ok {
			return false
		}
	}
	return true
}

// AddValue keeps one value of a label s is kept of.
func (s *Seen) AddValue(l, v string) bool { return s.add(l, v) }

// Every takes s to have every value of a label it is kept of, as a label a
// series came without, or one no selector it reads carries. It reports
// whether that is new.
func (s *Seen) Every(l string) bool {
	if _, ok := s.values[l]; !ok || s.all[l] {
		return false
	}
	s.every(l)
	return true
}

// add keeps a value of l, or every value once past the bounds; it reports
// whether s changed.
func (s *Seen) add(l, v string) bool {
	vs, ok := s.values[l]
	switch {
	case !ok || s.all[l] || vs[v]:
		return false
	case len(vs) >= MaxSeenValues || s.bytes+len(l)+len(v) > MaxSeenBytes:
		s.every(l)
	default:
		vs[v] = true
		s.bytes += len(l) + len(v)
	}
	return true
}

// Merge keeps what other has seen beside what s has, of the labels s is
// kept of: it reports whether s changed.
func (s *Seen) Merge(other *Seen) bool {
	if other == nil {
		return false
	}
	changed := false
	for l := range s.values {
		if other.all[l] {
			changed = s.Every(l) || changed
			continue
		}
		for _, v := range slices.Sorted(maps.Keys(other.values[l])) {
			changed = s.add(l, v) || changed
		}
	}
	return changed
}

// Gained is what s has seen that was hasn't: by label, the values added,
// and the labels it now takes to have every value. A label s isn't kept
// of gains nothing.
func (s *Seen) Gained(was *Seen) (values map[string][]string, every []string) {
	values = map[string][]string{}
	for _, l := range slices.Sorted(maps.Keys(s.values)) {
		if s.all[l] {
			if was == nil || !was.all[l] {
				every = append(every, l)
			}
			continue
		}
		for _, v := range slices.Sorted(maps.Keys(s.values[l])) {
			if was == nil || !was.values[l][v] {
				values[l] = append(values[l], v)
			}
		}
	}
	return values, every
}

// Clone is a copy of s, which changes apart from it.
func (s *Seen) Clone() *Seen {
	if s == nil {
		return nil
	}
	out := &Seen{values: make(map[string]map[string]bool, len(s.values)), all: maps.Clone(s.all), bytes: s.bytes}
	for l, vs := range s.values {
		out.values[l] = maps.Clone(vs)
	}
	return out
}

// RuleEntry says which signals' windows the rules it names are judged
// against, and on which labels (docs/design/signals.md, "Which rules a
// signal judges"): the rules whose names match Rules, or else whose labels
// have the values in Labels.
type RuleEntry struct {
	Rules  string          `json:"rules,omitempty"`
	Labels incident.Labels `json:"labels,omitempty"`
	// Signals are the signals whose windows its rules are judged against:
	// a window of another signal is, to them, as if it weren't there.
	Signals []string `json:"signals"`
	// Match, when not nil, are the labels its rules' firings are matched
	// on against those windows, in place of each signal's; empty for none.
	Match []string `json:"match"`
	// Lead, when not nil, is how long before a window of its signals a
	// firing of its rules still catches it, in place of each signal's
	// (docs/design/judging.md, item 1): from 0 to LeadBound. Nil follows
	// each signal's.
	Lead *time.Duration `json:"lead_ns,omitempty"`
	// Require are labels a firing of its rules and a window of its signals
	// must both carry for the one to catch the other (docs/design/judging.md,
	// "Coincidences"): against those windows, a firing that lacks one, or
	// whose window lacks it, agrees with none. None, they agree as ever.
	Require []string `json:"require,omitempty"`
	// Judged, when false, says its rules are judged by nothing
	// (docs/design/judging.md, "Rules judged by nothing"): their firings
	// counted, never white nor black, catching nothing. An entry gives it
	// or Signals, not both. Nil, as true, judges them by its signals.
	Judged *bool `json:"judged,omitempty"`
	re     *regexp.Regexp
	idx    []int
}

// Signals are the named signals a report's firings are judged against, and
// the rule entries, in order.
type Signals struct {
	List    []Signal
	Entries []RuleEntry
	// entryOf is each rule's entry, an index in Entries, -1 for none: found
	// once a rule, as Index found it.
	entryOf map[string]int
	// looked counts the entries looked for, a rule each: what judging with
	// entries costs.
	looked *atomic.Int64
	// maxLead is the longest lead a signal or an entry gives of its own,
	// 0 for none: worked out once, as every catch looks at it.
	maxLead time.Duration
	// unjudged says an entry says its rules are judged by nothing: only
	// then is a rule's entry looked up for it (NotJudged).
	unjudged bool
}

// NewSignals are signals and rule entries to judge by, the entries' rule
// patterns compiled: an entry naming a signal not among them names none.
// Their rules' entries are looked for once Index says the rules' labels.
func NewSignals(list []Signal, entries []RuleEntry) *Signals {
	s := &Signals{List: list, Entries: slices.Clone(entries), looked: &atomic.Int64{}}
	for _, x := range list {
		if x.Lead != nil {
			s.maxLead = max(s.maxLead, *x.Lead)
		}
	}
	for i := range s.Entries {
		e := &s.Entries[i]
		if e.Lead != nil {
			s.maxLead = max(s.maxLead, *e.Lead)
		}
		s.unjudged = s.unjudged || e.NotJudged()
		if e.Rules != "" {
			e.re, _ = regexp.Compile(e.Rules)
		}
		e.idx = nil
		for _, name := range e.Signals {
			if j := s.signal(name); j >= 0 {
				e.idx = append(e.idx, j)
			}
		}
	}
	return s
}

// Named reports whether there are named signals to judge by.
func (s *Signals) Named() bool { return s != nil && len(s.List) > 0 }

// Looked is how many times a rule's entry was looked for.
func (s *Signals) Looked() int64 {
	if s == nil || s.looked == nil {
		return 0
	}
	return s.looked.Load()
}

// signal is the place in List of the signal named name, -1 for none: of
// none named, or of nil, none.
func (s *Signals) signal(name string) int {
	if s == nil {
		return -1
	}
	return slices.IndexFunc(s.List, func(x Signal) bool { return x.Name == name })
}

// NotInEffect reports whether in is a window of a signal not in effect
// (docs/design/judging.md, item 5): of a named signal, found, and not among
// those o judges by, whether it was taken away on the Settings page,
// dropped by a start without it, or set aside at a start past eight. It
// keeps no rule's record (RecordOf), and only the rules with no entry may
// catch it (Agrees). A window of the impact signal with no name has no
// signal, and is none.
func (o Options) NotInEffect(in incident.Incident) bool {
	return in.Signal != "" && in.Candidate && !o.InEffect(in.Signal)
}

// InEffect reports whether o judges by the named signal name: a window of
// one it doesn't, or the incident a confirmation of one wrote, is caught by
// the rules with no entry alone.
func (o Options) InEffect(name string) bool { return o.Signals.signal(name) >= 0 }

// Index is s with each rule's entry found once, by the rules' labels: the
// first entry, in order, whose pattern matches the rule's name; else the
// first whose labels the rule has. The name decides before any label, as
// it does for a team. Entries with no named signal in effect are indexed
// too: they keep their rules from the windows of signals not in effect
// (Agrees).
func (s *Signals) Index(labels map[string]map[string]string) *Signals {
	if !s.Named() && (s == nil || len(s.Entries) == 0) {
		return s
	}
	out := *s
	out.entryOf = make(map[string]int, len(labels))
	for rule, l := range labels {
		out.entryOf[rule] = s.find(rule, l)
	}
	return &out
}

// find is the rule's entry, an index in Entries, -1 for none.
func (s *Signals) find(rule string, labels map[string]string) int {
	if s.looked != nil {
		s.looked.Add(1)
	}
	for i, e := range s.Entries {
		if e.re != nil && e.re.MatchString(rule) {
			return i
		}
	}
	for i, e := range s.Entries {
		if len(e.Labels) > 0 && hasValues(labels, e.Labels) {
			return i
		}
	}
	return -1
}

// hasValues reports whether labels have, for each label named, one of its
// values.
func hasValues(labels map[string]string, want incident.Labels) bool {
	for k, vs := range want {
		if v, ok := labels[k]; !ok || !slices.Contains(vs, v) {
			return false
		}
	}
	return true
}

// Entry is the rule's entry, nil for none: as Index found it, or, of a
// rule it wasn't told of, by its name alone.
func (s *Signals) Entry(rule string) *RuleEntry {
	if i := s.entryIndex(rule); i >= 0 {
		return &s.Entries[i]
	}
	return nil
}

// KeepsNoRecordOnly reports whether the rule's entry ties it only to signals
// that keep no record (Signal.Record false): reading them never judges its
// firings, only an incident written down or a window of them does. An
// entry that says judged: false, or names no signal in effect, is not such.
func (s *Signals) KeepsNoRecordOnly(rule string) bool {
	e := s.Entry(rule)
	if e == nil || e.NotJudged() || len(e.idx) == 0 {
		return false
	}
	for _, i := range e.idx {
		if s.List[i].Record {
			return false
		}
	}
	return true
}

// EntryNumber is the rule's entry's place in Entries, from 1; 0 for none.
func (s *Signals) EntryNumber(rule string) int { return s.entryIndex(rule) + 1 }

func (s *Signals) entryIndex(rule string) int {
	if !s.Named() {
		return -1
	}
	return s.entryAt(rule)
}

// entryAt is the rule's entry's place in Entries, -1 for none, named
// signals in effect or none: what keeps a rule from the windows of a
// signal not in effect (judgingOf).
func (s *Signals) entryAt(rule string) int {
	if s == nil || len(s.Entries) == 0 {
		return -1
	}
	i, ok := s.entryOf[rule]
	if !ok {
		i = s.find(rule, nil)
	}
	return i
}

// Ties are the signals, as indexes in List, that could have seen the
// incident a firing of rule with labels would catch (docs/design/signals.md,
// "The record, signal by signal"): its rule entry's signals, and no others;
// else each signal for which each label it is matched on (its own, or
// inEffect) that the firing has, has a value the signal returned; and,
// when none of those keeps the record, every signal that does too: a
// firing whose values no signal that keeps the record has had waits for
// the latest start of them all, whatever a signal matched on no labels
// ties it to.
func (s *Signals) Ties(rule string, labels map[string]string, inEffect []string) []int {
	if !s.Named() {
		return nil
	}
	if e := s.Entry(rule); e != nil {
		return e.idx
	}
	var out []int
	keeps := false
	for i, x := range s.List {
		if x.Seen.Ties(labels, x.matchOr(inEffect)) {
			out = append(out, i)
			keeps = keeps || x.Record
		}
	}
	if keeps {
		return out
	}
	for i, x := range s.List {
		if x.Record && !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	slices.Sort(out)
	return out
}

// TiesByLabels are the signals that could have seen a firing with labels,
// by what each has seen alone, no rule entry asked (Ties without one), as
// indexes in List; and whether none of those keeps the record, so that
// every signal that does is among them too (FellBack): the signals lapilli
// serve ties an alert to, a rule's entry looked for when it is read.
func (s *Signals) TiesByLabels(labels map[string]string, inEffect []string) (ties []int, fellBack bool) {
	if !s.Named() {
		return nil, false
	}
	keeps := false
	for i, x := range s.List {
		if x.Seen.Ties(labels, x.matchOr(inEffect)) {
			ties = append(ties, i)
			keeps = keeps || x.Record
		}
	}
	if keeps {
		return ties, false
	}
	for i, x := range s.List {
		if x.Record && !slices.Contains(ties, i) {
			ties = append(ties, i)
		}
	}
	slices.Sort(ties)
	return ties, true
}

// SignalBits are how lapilli serve keeps the signals an alert is tied to:
// a bit each, by Signal.Bit, and FellBackBit when none it was tied to by
// its labels keeps the record, so every signal that does was taken too.
const (
	MaxSignalBit = 7
	FellBackBit  = int64(1) << 8
)

// Bits are the signals at the indexes given, as bits (SignalBits): one
// with no bit yet (lapilli serve's, before the ledger keeps it) is none.
func (s *Signals) Bits(idx []int, fellBack bool) int64 {
	var out int64
	for _, i := range idx {
		if b := s.List[i].Bit; b >= 0 && b <= MaxSignalBit {
			out |= 1 << b
		}
	}
	if fellBack {
		out |= FellBackBit
	}
	return out
}

// FromBits are the signals of bits (SignalBits), as indexes in List: a
// bit no signal of List has is none's, and a signal with no bit yet (one
// lapilli serve was started with that the ledger doesn't keep yet: a
// replica that follows a leader started without it, or before the
// leader's first round) is tied to no alert.
func (s *Signals) FromBits(bits int64) []int {
	if !s.Named() {
		return nil
	}
	var out []int
	for i, x := range s.List {
		if x.Bit >= 0 && x.Bit <= MaxSignalBit && bits&(1<<x.Bit) != 0 {
			out = append(out, i)
		}
	}
	return out
}

// TiedOf are the signals a firing of rule, tied by its labels to bits, is
// tied to, as indexes in List: its rule entry's, when it has one, else
// those of bits.
func (s *Signals) TiedOf(rule string, bits int64) []int {
	if e := s.Entry(rule); e != nil {
		return e.idx
	}
	return s.FromBits(bits)
}

// Names are the names of the signals at the indexes given.
func (s *Signals) Names(idx []int) []string {
	out := make([]string, 0, len(idx))
	for _, i := range idx {
		out = append(out, s.List[i].Name)
	}
	return out
}

// judging is what judges a firing of a rule against an incident, looked
// up once: the incident's signal, by its place in Signals.List, when it is
// a window of a signal in effect or a confirmation of one, which carries
// its window's signal (-1 for none); gone, when it is a window of a signal
// not in effect, or a confirmation of one; and then, of either, the rule's
// entry, nil for none.
type judging struct {
	sig   int
	gone  bool
	entry *RuleEntry
}

// judgingOf looks up what judges a firing of rule against in.
func (o Options) judgingOf(rule string, in incident.Incident) judging {
	j := judging{sig: -1}
	if in.Signal == "" {
		return j // written down, copied in, or the signal with no name's
	}
	// A rule entry keeps its rules from the windows of signals in use; and
	// from those of a signal not in effect, which only the rules with no
	// entry catch (docs/design/judging.md, item 5): its entries are read
	// for it with no named signal in effect too.
	if j.sig = o.Signals.signal(in.Signal); j.sig < 0 {
		j.gone = true
		if i := o.Signals.entryAt(rule); i >= 0 {
			j.entry = &o.Signals.Entries[i]
		}
		return j
	}
	j.entry = o.Signals.Entry(rule)
	return j
}

// catchesGone reports whether a rule judged by j may catch a window of a
// signal not in effect, or the incident a confirmation of one wrote, which
// is caught as its window was: a rule with no entry alone, the entries
// read as they are while their signals are. A rule an entry says is judged
// by nothing (judged: false, docs/design/judging.md, item 3) has an entry,
// and so never catches one either.
func catchesGone(j judging) bool { return j.entry == nil }

// leadOf is the lead j judges by against in (LeadFor).
func (o Options) leadOf(j judging, in incident.Incident) time.Duration {
	if j.sig < 0 {
		return o.Lead
	}
	if e := j.entry; e != nil && e.Lead != nil && slices.Contains(e.Signals, in.Signal) {
		return *e.Lead
	}
	if l := o.Signals.List[j.sig].Lead; l != nil {
		return *l
	}
	return o.Lead
}

// LeadFor is how long before in's start a firing of rule still catches it
// (docs/design/judging.md, "Which lead a firing is judged by"): of a
// window of a signal in effect, or the incident a confirmation of one
// wrote, the lead of the rule's entry when it names that signal and gives
// one; else the signal's own, when it gives one; else Options.Lead, as of
// every incident written down, copied in or read from a file, a window of
// the signal with no name, and one of a signal no longer in effect.
func (o Options) LeadFor(rule string, in incident.Incident) time.Duration {
	return o.leadOf(o.judgingOf(rule, in), in)
}

// MaxLead is the longest lead in effect: Options.Lead, each signal's and
// each rule entry's. What reaches back from an incident to the firings it
// can catch reaches by it.
func (o Options) MaxLead() time.Duration {
	if o.Signals.Named() {
		return max(o.Lead, o.Signals.maxLead)
	}
	return o.Lead
}

// LongestLeadFor is the longest lead any rule is judged by against in: of a
// window of a signal in effect (or a confirmation of one), its signal's
// and that of each entry naming it that gives one; else Options.Lead.
func (o Options) LongestLeadFor(in incident.Incident) time.Duration {
	if in.Signal == "" || !o.Signals.Named() {
		return o.Lead
	}
	i := o.Signals.signal(in.Signal)
	if i < 0 {
		return o.Lead
	}
	return o.Signals.longestLead(i, o.Lead)
}

// longestLead is the longest lead any rule is judged by against the windows
// of the signal at i, lead the one in effect.
func (s *Signals) longestLead(i int, lead time.Duration) time.Duration {
	out := lead
	if l := s.List[i].Lead; l != nil {
		out = *l
	}
	for _, e := range s.Entries {
		if e.Lead != nil && slices.Contains(e.Signals, s.List[i].Name) {
			out = max(out, *e.Lead)
		}
	}
	return out
}

// Reach is, with named signals, the most over each signal of the longest
// lead any rule is judged by against its windows (LongestLeadFor) and its
// "for": how long after a firing's start a window it catches may still be
// found, its start up to that lead later and found once it was on for its
// "for". ok is false with no named signal.
func (o Options) Reach() (time.Duration, bool) {
	if !o.Signals.Named() {
		return 0, false
	}
	var out time.Duration
	for i, x := range o.Signals.List {
		out = max(out, o.Signals.longestLead(i, o.Lead)+x.For)
	}
	return out, true
}

// Leads reports whether a signal or a rule entry gives a lead of its own.
func (s *Signals) Leads() bool {
	if !s.Named() {
		return false
	}
	return slices.ContainsFunc(s.List, func(x Signal) bool { return x.Lead != nil }) ||
		slices.ContainsFunc(s.Entries, func(e RuleEntry) bool { return e.Lead != nil })
}

// Agrees reports whether a firing of rule with labels agrees with an
// incident on the labels it is matched on, and may catch it at all
// (docs/design/signals.md, "Judged by its own match"): of a signal's
// window, a rule entry for rule must name that signal, its match, when it
// gives one, is the one, and the labels it requires both must carry; else
// the incident's own (Incident.Match); else the match in effect. A window
// of a signal not in effect (NotInEffect), and the incident a confirmation
// of one wrote, agree only with a rule with no entry, on their own match.
// An incident written down has no signal, and is matched on the match in
// effect, for every rule alike.
func (o Options) Agrees(rule string, labels map[string]string, in incident.Incident) bool {
	return o.agrees(o.judgingOf(rule, in), labels, in)
}

// agrees is Agrees, of what judges looked up (judgingOf).
func (o Options) agrees(j judging, labels map[string]string, in incident.Incident) bool {
	ok, _ := o.agreesLoose(j, labels, in)
	return ok
}

// agreesLoose is agrees, and whether it agreed though the firing lacks a
// label of the match in effect that the incident has (Options.Match): a
// firing with no service agrees with every service's incident. With
// --match-strict that firing doesn't agree, and lacked is never given.
// lacked names the labels it lacks, of the match in effect: the incident's
// own, the rule entry's, or else Options.Match.
func (o Options) agreesLoose(j judging, labels map[string]string, in incident.Incident) (agrees bool, lacked []string) {
	match, ok := o.matchFor(j, labels, in)
	return o.agreeOn(ok, labels, in, match)
}

// matchFor is the labels a firing is matched with an incident on, and
// whether the rule may catch it at all (agrees): the incident's own, the
// rule entry's, or else Options.Match. ok is false for a rule an entry
// keeps from the signal's windows, and for one that lacks a label the entry
// requires of both.
func (o Options) matchFor(j judging, labels map[string]string, in incident.Incident) (match []string, ok bool) {
	match = o.Match
	if in.Match != nil {
		match = in.Match
	}
	if j.gone {
		// On the labels it was found with (incidents.match_labels), by a
		// rule with no entry alone.
		return match, catchesGone(j)
	}
	if e := j.entry; e != nil {
		if !slices.Contains(e.Signals, in.Signal) {
			return nil, false
		}
		if e.Match != nil {
			match = e.Match
		}
		// Labels both must carry (docs/design/judging.md, "Coincidences"):
		// a node's alert with no service catches no service's window.
		for _, k := range e.Require {
			if _, ok := labels[k]; !ok || len(in.Labels[k]) == 0 {
				return nil, false
			}
		}
	}
	return match, true
}

// agreeOn says whether the incident's labels agree with a firing's on the
// match, given ok, and which labels of it the firing lacks when it agrees
// loose (agreesLoose).
func (o Options) agreeOn(ok bool, labels map[string]string, in incident.Incident, match []string) (agrees bool, lacked []string) {
	if !ok || !in.Labels.Agree(labels, match) {
		return false, nil
	}
	if l := in.Labels.Lacked(labels, match); len(l) > 0 {
		if o.MatchStrict {
			return false, nil
		}
		return true, l
	}
	return true, nil
}
