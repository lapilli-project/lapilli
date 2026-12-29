package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The board (docs/design/board.md). The clock is the package's fixed one,
// 2026-11-03 12:00 UTC: the seven days are 2026-10-28 to today.

var tagRE = regexp.MustCompile(`<[^>]*>`)

// plainBoard is the sentence of a board, and its line, as text.
func plainBoard(v *boardView) (string, string) {
	return tagRE.ReplaceAllString(string(v.Pre+v.Link+v.Post), ""), tagRE.ReplaceAllString(string(v.Line), "")
}

func boardOf(t *testing.T, s *Server, target string) *boardView {
	t.Helper()
	b := viewOf(t, s, "overview", target, s.overview).(dashboard).Board
	if b == nil {
		t.Fatalf("%s: no board", target)
	}
	return b
}

// boardCall is s.board for the incidents given, with the tallies and
// owners the overview has.
func boardCall(t *testing.T, s *Server, incs []ledger.Incident, replayedFrom time.Time, tried bool) *boardView {
	t.Helper()
	return boardRead(t, s, incs, replayedFrom, time.Time{}, tried)
}

// boardRead is boardCall with the server behind, its last run having read to
// read; zero, it isn't behind.
func boardRead(t *testing.T, s *Server, incs []ledger.Incident, replayedFrom, read time.Time, tried bool) *boardView {
	t.Helper()
	ctx := context.Background()
	tl, err := s.tallies(ctx, weeks)
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.owners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.board(ctx, "en", tl, o, nil, incs, replayedFrom, read, tried)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func inc(id string, start, end time.Time, catchers ...string) ledger.Incident {
	x := ledger.Incident{Incident: incident.Incident{ID: id, Title: id, Start: start, End: end}, Counts: true}
	for _, r := range catchers {
		x.CaughtBy = append(x.CaughtBy, verdict.Catch{Rule: r})
	}
	return x
}

func bat(day string, h, m int) time.Time {
	d, err := time.Parse("2006-01-02", day)
	if err != nil {
		panic(err)
	}
	return d.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
}

// cellOf is the hour h of the day number i of the seven.
func cellOf(v *boardView, i, h int) *boardCell { return &v.Days[i].Cells[h] }

func TestBoardSentence(t *testing.T) {
	parallel(t)
	type counts struct{ missed, noisy, caught, unknown, total int }
	say := func(l string, c counts, fired, white, nothing, unjudged int) (string, string, *boardView) {
		v := &boardView{Firings: fired, White: white, Nothing: nothing, Unjudged: unjudged, only: map[string]string{capMissed: "the/one", capNoisy: "the/one"}}
		v.sentence(l, c.missed, c.noisy, c.caught, c.unknown, c.total)
		a, b := plainBoard(v)
		return a, b, v
	}
	for _, c := range []struct {
		name                         string
		c                            counts
		fired, white, nothing, unjud int
		sentence, line, href         string
	}{
		{"some missed", counts{3, 1, 13, 0, 17}, 110, 21, 37, 52, "3 incidents missed", "14 of 17 caught. Alerts fired 110 times: 21 caught something, 52 not judged.", "/incidents?days=7&state=missed"},
		{"one missed", counts{1, 0, 1, 0, 2}, 5, 2, 3, 0, "1 incident missed", "1 of 2 caught. Alerts fired 5 times: 2 caught something.", "/incidents/the%2Fone"},
		{"only noisy", counts{0, 1, 16, 0, 17}, 110, 21, 89, 0, "1 incident caught only by noisy rules", "17 of 17 caught. Alerts fired 110 times: 21 caught something.", "/incidents/the%2Fone"},
		{"noisy ones", counts{0, 4, 13, 0, 17}, 10, 0, 10, 0, "4 incidents caught only by noisy rules", "17 of 17 caught. Alerts fired 10 times: 0 caught something.", "/incidents?days=7&state=noisy"},
		{"all caught", counts{0, 0, 17, 0, 17}, 110, 21, 89, 0, "Every incident caught", "17 of 17 caught. Alerts fired 110 times: 21 caught something.", ""},
		{"none written down", counts{}, 110, 21, 89, 0, "No incident in these 7 days", "Alerts fired 110 times: 21 caught something.", ""},
		{"none fired", counts{}, 0, 0, 0, 0, "No incident in these 7 days", "No alert fired.", ""},
		{"not known", counts{0, 0, 3, 2, 5}, 4, 1, 3, 0, "No incident missed", "3 of 5 caught. 2 not known. Alerts fired 4 times: 1 caught something.", ""},
		{"nothing backtested", counts{0, 0, 0, 2, 2}, 0, 0, 0, 0, "No incident of these 7 days was backtested", "0 of 2 caught. 2 not known. No alert fired.", ""},
		{"one of one", counts{0, 0, 1, 0, 1}, 1, 1, 0, 0, "Every incident caught", "1 of 1 caught. An alert fired once, and it caught something.", ""},
		{"one black", counts{}, 1, 0, 1, 0, "No incident in these 7 days", "An alert fired once, and it caught nothing.", ""},
		{"one unjudged", counts{}, 1, 0, 0, 1, "No incident in these 7 days", "An alert fired once, and it was not judged.", ""},
	} {
		got, line, v := say("en", c.c, c.fired, c.white, c.nothing, c.unjud)
		if got != c.sentence || line != c.line || v.Href != c.href || v.Missed != (c.c.missed > 0) {
			t.Errorf("%s:\n got %q / %q / %q\nwant %q / %q / %q", c.name, got, line, v.Href, c.sentence, c.line, c.href)
		}
		// Only the count and what follows it link and are counted up.
		if c.href != "" && !strings.Contains(string(v.Link), "<span class=\"num\"") && !strings.HasPrefix(string(v.Link), "1 ") {
			t.Errorf("%s: the link's number isn't counted up: %s", c.name, v.Link)
		}
	}
	// What wasn't read, or a quiet window excused, isn't said not to have been.
	for _, c := range []struct {
		name           string
		v              boardView
		sentence, line string
	}{
		{"behind", boardView{Behind: true, Unknown: true}, "No incident in the hours read so far", "No alert fired in the hours backtested."},
		{"backtested in part", boardView{Unknown: true}, "No incident in these 7 days", "No alert fired in the hours backtested."},
		{"all excused", boardView{Excused: 2}, "No incident in these 7 days", "No alert fired outside quiet windows."},
	} {
		c.v.sentence("en", 0, 0, 0, 0, 0)
		if a, b := plainBoard(&c.v); a != c.sentence || b != c.line {
			t.Errorf("%s: got %q / %q, want %q / %q", c.name, a, b, c.sentence, c.line)
		}
	}
	// Korean, as the product says it: 탐지 and 미탐, in the 해요 style.
	for _, c := range []struct {
		c              counts
		fired, w, n, u int
		sentence, line string
	}{
		{counts{3, 0, 14, 0, 17}, 110, 21, 37, 52, "인시던트 3건을 탐지하지 못했어요", "17건 중 14건을 탐지했어요. 알림 110건 중 정탐은 21건, 판정 안 됨은 52건이에요."},
		{counts{0, 2, 15, 0, 17}, 40, 3, 37, 0, "노이즈 규칙만 탐지한 인시던트가 2건 있어요", "17건 중 17건을 탐지했어요. 알림 40건 중 정탐은 3건이에요."},
		{counts{0, 0, 17, 0, 17}, 0, 0, 0, 0, "인시던트를 모두 탐지했어요", "17건 중 17건을 탐지했어요. 울린 알림은 없어요."},
		{counts{}, 5, 1, 4, 0, "7일 동안 인시던트가 없었어요", "알림 5건 중 정탐은 1건이에요."},
		{counts{1, 0, 0, 0, 1}, 1, 0, 1, 0, "인시던트 1건을 탐지하지 못했어요", "1건 중 0건을 탐지했어요. 알림이 1건 울렸고 오탐이에요."},
	} {
		got, line, _ := say("ko", c.c, c.fired, c.w, c.n, c.u)
		if got != c.sentence || line != c.line {
			t.Errorf("ko: got %q / %q, want %q / %q", got, line, c.sentence, c.line)
		}
	}
}

// TestBoardTexts: every text the board says is in every language, and the
// page is drawn in each.
func TestBoardTexts(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	for _, l := range Langs() {
		for _, path := range []string{"/", "/?team=checkout"} {
			if r := httptestGet(s, path, l); !strings.Contains(r, `class="board-card"`) {
				t.Fatalf("%s %s: no board", l, path)
			}
		}
	}
	for _, key := range []string{"The last 7 days", "Alerts and incidents, hour by hour", "‹1 incident missed›", "‹%s incidents missed›",
		"Every incident caught", "No incident in these 7 days", "No incident missed", "No incident of these 7 days was backtested",
		"%[1]s of %[2]s caught.", "No incident in the hours read so far", "No alert fired outside quiet windows.", "No alert fired in the hours backtested.",
		"1 caught something", "1 caught nothing", "1 excused by a quiet window", "excused by a quiet window", "%d incidents missed", "%d incidents caught", "%d incidents caught only by noisy rules", "%d incidents not known", "Show 1 more figure", "%s not known.", "No alert fired.",
		"An alert fired once, and it caught something.", "An alert fired once, and it caught nothing.", "An alert fired once, and it was not judged.",
		"Skip the board", "Show as a table", "Show 1 more", "Show %d more", "Show %d more figures", "Show 1 more rule", "Show %d more rules",
		"%[1]s %[2]d:00", "%d caught something", "%d caught nothing", "%d excused by a quiet window", "Incident caught", "Caught only by noisy rules",
		"Incident missed", "Incident not known"} {
		for _, l := range []string{"es", "ja", "ko"} {
			if catalogs[l][key] == "" {
				t.Errorf("%s has no translation of %q", l, key)
			}
		}
	}
	for key, want := range map[string]string{"Incident caught": "탐지한 인시던트", "Caught only by noisy rules": "노이즈 규칙만 탐지", "Incident missed": "미탐 인시던트",
		"caught something": "정탐", "caught nothing": "오탐", "not judged": "판정 안 됨", "Show as a table": "표로 보기"} {
		if got := catalogs["ko"][key]; got != want {
			t.Errorf("ko %q: %q, want %q", key, got, want)
		}
	}
}

func httptestGet(s *Server, path, lang string) string {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w.Body.String()
}

// reportOf is GET /api/v1/report for the board's span.
type boardReport struct {
	Unjudged int
	Firings  []struct {
		Rule     string
		Start    time.Time
		White    bool
		NoRecord bool `json:"no_record"`
	}
	Incidents []struct {
		ID       string
		Start    time.Time
		CaughtBy []struct{ Rule string } `json:"caught_by"`
		NotKnown bool                    `json:"not_known"`
	}
}

func reportFor(t *testing.T, s *Server, v *boardView) boardReport {
	t.Helper()
	code, body, _ := get(t, s.Handler(), "/api/v1/report?from="+v.From.UTC().Format(time.RFC3339)+"&to="+v.To.UTC().Format(time.RFC3339))
	if code != 200 {
		t.Fatalf("report: %d %s", code, body)
	}
	var rep boardReport
	if err := json.Unmarshal([]byte(body), &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

// TestBoardTotals: the board's firings, caught, nothing, not judged and its
// incidents are those the report gives for the same span, and each hour's
// pebbles are the report's firings of that hour of the clock, by verdict and
// size, on a ledger with a record and on one without.
func TestBoardTotals(t *testing.T) {
	parallel(t)
	for name, s := range map[string]*Server{"demo": demoServer(t), "no record": facetServerOf(t, false), "record": facetServerOf(t, true)} {
		v := boardOf(t, s, "/")
		rep := reportFor(t, s, v)
		var white, black, unjudged int
		type key struct{ day, hour int }
		by := map[key][3]int{}
		for _, f := range rep.Firings {
			k := key{int(s.l.Day(f.Start) - s.l.Day(v.From)), f.Start.In(s.cfg.Loc).Hour()}
			c := by[k]
			switch {
			case f.White:
				white++
				c[0]++
			case f.NoRecord:
				unjudged++
				c[2]++
			default:
				black++
				c[1]++
			}
			by[k] = c
		}
		if v.Firings != len(rep.Firings) || v.White != white || v.Nothing != black || v.Unjudged != unjudged || rep.Unjudged != unjudged {
			t.Errorf("%s: the board has %d firings, %d caught, %d nothing, %d not judged; the report %d, %d, %d, %d (unjudged %d)",
				name, v.Firings, v.White, v.Nothing, v.Unjudged, len(rep.Firings), white, black, unjudged, rep.Unjudged)
		}
		if white+black+unjudged == 0 {
			t.Fatalf("%s: nothing fired", name)
		}
		size := func(n int) string {
			switch {
			case n >= 4:
				return " s3"
			case n >= 2:
				return " s2"
			}
			return ""
		}
		sizes := map[string]bool{}
		for i := range v.Days {
			for h := range v.Days[i].Cells {
				c := cellOf(v, i, h)
				var want []string
				for k, n := range by[key{i, h}] {
					if n > 0 {
						want = append(want, []string{"w", "b", "u"}[k]+size(n))
					}
				}
				if len(want) == 0 && c.Excused > 0 {
					want = []string{"e" + size(c.Excused)} // drawn, and in no count
				}
				if !slices.Equal(c.Stones, want) {
					t.Errorf("%s: day %d hour %d has %v, the report's firings make %v", name, i, h, c.Stones, want)
				}
				for _, st := range c.Stones {
					sizes[st] = true
				}
			}
		}
		if name == "demo" {
			for _, st := range []string{"w s3", "b", "b s2", "b s3"} {
				if !sizes[st] {
					t.Errorf("the demo's board has no %q pebble: %v", st, sizes)
				}
			}
		}
		if name == "no record" && !sizes["u"] && !sizes["u s2"] && !sizes["u s3"] {
			t.Errorf("a ledger with no record has no pebble that isn't judged: %v", sizes)
		}
		// The incidents, as the report counts those that began in the span.
		var missed, caught, unknown int
		for _, x := range rep.Incidents {
			switch {
			case x.NotKnown:
				unknown++
			case len(x.CaughtBy) == 0:
				missed++
			default:
				caught++
			}
		}
		if v.N.Total != len(rep.Incidents) || v.N.Missed != missed || v.N.Caught+v.N.Noisy != caught || v.N.Unknown != unknown {
			t.Errorf("%s: the board has %+v incidents, the report %d: %d caught, %d missed, %d not known", name, v.N, len(rep.Incidents), caught, missed, unknown)
		}
	}
}

// TestBoardTeam: with a team picked the board holds only its rules' firings
// and its incidents, judged by its record, and every link keeps the team.
func TestBoardTeam(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := demoServer(t)
	all := boardOf(t, s, "/")
	o, err := s.owners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"checkout", "search"} {
		v := boardOf(t, s, "/?team="+name)
		tm, _ := o.team(name)
		rep, err := s.ledgerReportFor(ctx, v.From, v.To, s.cfg.Options, true, &tm)
		if err != nil {
			t.Fatal(err)
		}
		var n, white, unjudged int
		for _, f := range rep.Firings {
			if o.rule[f.Rule] != tm.ID {
				continue
			}
			n++
			if f.White {
				white++
			}
			if f.NoRecord {
				unjudged++
			}
		}
		if v.Firings != n || v.White != white || v.Unjudged != unjudged || n == 0 || n >= all.Firings {
			t.Errorf("%s: %d firings, %d caught, %d not judged; the report's %d, %d, %d (everyone's %d)", name, v.Firings, v.White, v.Unjudged, n, white, unjudged, all.Firings)
		}
		if v.N.Total > all.N.Total {
			t.Errorf("%s: more incidents than everyone's: %+v, %+v", name, v.N, all.N)
		}
		body := httptestGet(s, "/?team="+name, "en")
		if !strings.Contains(body, `<button type="button" class="hit" popovertarget="hour-`) {
			t.Fatalf("%s: no hour opens", name)
		}
		var links [][]string
		for _, pop := range regexp.MustCompile(`(?s)<div popover class="hour-pop".*?</div>\n.*?</div>`).FindAllString(body, -1) {
			links = append(links, regexp.MustCompile(`<a href="([^"]*)"`).FindAllStringSubmatch(pop, -1)...)
		}
		if len(links) == 0 {
			t.Fatalf("%s: no hour has a link", name)
		}
		for _, m := range links {
			if !strings.Contains(m[1], "team="+name) {
				t.Errorf("%s: a link drops the team: %s", name, m[1])
			}
		}
		if sent := regexp.MustCompile(`class="spot[^"]*" href="([^"]*)"`).FindStringSubmatch(body); sent != nil && !strings.Contains(sent[1], "team="+name) {
			t.Errorf("%s: the sentence's link drops the team: %s", name, sent[1])
		}
	}
}

// TestBoardIncidents: the capsules of an incident begun before the seven
// days, one with no end, one across midnight, one not known; the worse of
// two in an hour picks the link; what is drawn is what is counted.
func TestBoardIncidents(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	incs := []ledger.Incident{
		// Begun before the seven days (they begin 2026-10-28), caught: drawn
		// from their first hour, open there, and counted, as what is drawn is.
		inc("before", bat("2026-10-27", 22, 0), bat("2026-10-28", 2, 30), "Errors"),
		// No end: it lasts as the verdict takes it, UnknownLen, an hour.
		inc("open", bat("2026-11-02", 20, 10), time.Time{}),
		// Across midnight, caught.
		inc("midnight", bat("2026-10-30", 22, 30), bat("2026-10-31", 1, 15), "Errors"),
		// Before what was backtested: neither caught nor missed.
		func() ledger.Incident {
			x := inc("unknown", bat("2026-11-01", 9, 0), bat("2026-11-01", 9, 50))
			x.Unreplayed = true
			return x
		}(),
		// Two in one hour: the missed is the link's.
		inc("fine", bat("2026-10-29", 14, 0), bat("2026-10-29", 14, 50), "Errors"),
		inc("worse", bat("2026-10-29", 14, 20), bat("2026-10-29", 14, 40)),
		// Not counted: impact windows nobody decided.
		func() ledger.Incident {
			x := inc("window", bat("2026-10-31", 5, 0), bat("2026-10-31", 6, 0))
			x.Counts = false
			return x
		}(),
	}
	v := boardCall(t, s, incs, time.Time{}, false)
	if v.N != (boardCounts{Total: 6, Caught: 3, Missed: 2, Unknown: 1}) || v.Incidents != 6 {
		t.Errorf("counted %+v, %d: what is drawn is what is counted", v.N, v.Incidents)
	}
	kinds := func(c *boardCell) string {
		var out []string
		for _, k := range c.Caps {
			s := k.Kind
			if k.First {
				s += "<"
			}
			if k.Last {
				s += ">"
			}
			if k.Open {
				s += "~"
			}
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		name    string
		day, hr int
		caps    string
		href    string
	}{
		{"before: open at the left, from the first hour", 0, 0, "caught~", "/incidents/before"},
		{"before: on to its last hour", 0, 2, "caught>", "/incidents/before"},
		{"before: and over", 0, 3, "", ""},
		{"open: with no end, as long as an unknown one is taken", 5, 20, "missed<", "/incidents/open"},
		{"open: and its last hour", 5, 21, "missed>", "/incidents/open"},
		{"midnight: begins", 2, 22, "caught<", "/incidents/midnight"},
		{"midnight: to the day's end", 2, 23, "caught>", "/incidents/midnight"},
		{"midnight: and the next row", 3, 0, "caught<", "/incidents/midnight"},
		{"midnight: ends", 3, 1, "caught>", "/incidents/midnight"},
		{"not known", 4, 9, "unknown<>", "/incidents/unknown"},
		{"the worse of two: missed over caught, its link", 1, 14, "caught<> missed<>", "/incidents/worse"},
	} {
		cell := cellOf(v, c.day, c.hr)
		if got := kinds(cell); got != c.caps || c.href != "" && !strings.HasSuffix(cell.Href, c.href) {
			t.Errorf("%s: %q linking %q, want %q linking %q", c.name, got, cell.Href, c.caps, c.href)
		}
	}
	if h := cellOf(v, 3, 5); h.Href != "" || len(h.Caps) > 0 {
		t.Errorf("a window nobody decided on is drawn: %+v", h)
	}
	// Said in the bubble and the name, in words.
	if c := cellOf(v, 1, 14); !strings.Contains(c.Name, "Incident missed") || !strings.Contains(c.Name, "Incident caught") || !strings.HasPrefix(c.Title, "Thursday 14:00") {
		t.Errorf("the hour's words: %q, %q", c.Name, c.Title)
	}
	// One missed that began before the seven days is on the board in red, so
	// the sentence says it, not "Every incident caught".
	v = boardCall(t, s, []ledger.Incident{inc("old", bat("2026-10-27", 22, 0), bat("2026-10-28", 2, 30)),
		inc("new", bat("2026-10-30", 9, 0), bat("2026-10-30", 9, 30), "Errors")}, time.Time{}, false)
	if v.N != (boardCounts{Total: 2, Caught: 1, Missed: 1}) || !v.Missed || !strings.Contains(string(v.Link), "1 incident missed") {
		t.Errorf("a missed incident drawn and not said: %+v, %q", v.N, v.Pre+v.Link+v.Post)
	}
	// Three that meet are one capsule, and are counted in words.
	v = boardCall(t, s, []ledger.Incident{inc("a", bat("2026-10-30", 9, 0), bat("2026-10-30", 9, 30)), inc("b", bat("2026-10-30", 9, 40), bat("2026-10-30", 10, 30)),
		inc("c", bat("2026-10-30", 9, 50), bat("2026-10-30", 9, 55), "Errors")}, time.Time{}, false)
	if c := cellOf(v, 2, 9); !slices.Equal(c.Kinds, []string{"Incident caught", "2 incidents missed"}) || !strings.Contains(c.Name, "2 incidents missed") {
		t.Errorf("two missed in an hour: %q, %q", c.Kinds, c.Name)
	}
	// The missed's ✕ is in its first hour on each row, begun before or not.
	v = boardCall(t, s, []ledger.Incident{inc("old", bat("2026-10-27", 22, 0), bat("2026-10-29", 1, 30))}, time.Time{}, false)
	for _, c := range []struct {
		day, hr int
		want    bool
	}{{0, 0, true}, {0, 1, false}, {1, 0, true}, {1, 1, false}} {
		if got := strings.Contains(cellOf(v, c.day, c.hr).Caps[0].Class(), "crossed"); got != c.want {
			t.Errorf("day %d hour %d: the ✕ %v, want %v", c.day, c.hr, got, c.want)
		}
	}
	// An incident that began in the seven days and runs past now is drawn to now.
	v = boardCall(t, s, []ledger.Incident{inc("now", bat("2026-11-03", 10, 0), bat("2026-11-04", 3, 0), "Errors")}, time.Time{}, false)
	if cellOf(v, 6, 11).Caps[0].Last == false || len(cellOf(v, 6, 13).Caps) != 0 {
		t.Errorf("an incident past now isn't drawn to its hour: %+v %+v", cellOf(v, 6, 12).Caps, cellOf(v, 6, 13).Caps)
	}
}

// TestBoardKnown: the hours to come, and the hours no run backtested.
func TestBoardKnown(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	v := boardCall(t, s, nil, time.Time{}, false)
	today := &v.Days[6]
	if !today.Today || cellOf(v, 6, 12).Todo || !cellOf(v, 6, 13).Todo || !cellOf(v, 6, 23).Todo || cellOf(v, 5, 23).Todo {
		t.Errorf("the hours to come: 12 %v, 13 %v, 23 %v, yesterday's 23 %v", cellOf(v, 6, 12).Todo, cellOf(v, 6, 13).Todo, cellOf(v, 6, 23).Todo, cellOf(v, 5, 23).Todo)
	}
	if v.Unknown {
		t.Error("with firings copied in, not backtested, a quiet hour is quiet")
	}
	// Nothing was ever backtested: an hour with nothing in it is not known.
	v = boardCall(t, s, nil, time.Time{}, true)
	for i := range v.Days {
		for h, c := range v.Days[i].Cells {
			if c.Firings == 0 && c.Excused == 0 && len(c.Caps) == 0 && !c.Todo && !c.Unknown {
				t.Fatalf("day %d hour %d is a quiet hour, though no run backtested it: %+v", i, h, c)
			}
			if (c.Firings > 0 || c.Excused > 0 || len(c.Caps) > 0) && c.Unknown {
				t.Fatalf("day %d hour %d has firings and is not known", i, h)
			}
		}
	}
	if !v.Unknown {
		t.Error("the board doesn't say an hour is not known")
	}
	// Backtested from the middle of the week: the hours before, with nothing
	// in them, are not known; those after are quiet; hours to come aren't either.
	from := bat("2026-11-01", 6, 0)
	v = boardCall(t, s, nil, from, true)
	for i := range v.Days {
		for h, c := range v.Days[i].Cells {
			before := !c.to.After(from)
			if c.Firings == 0 && c.Excused == 0 && len(c.Caps) == 0 && !c.Todo && c.Unknown != before {
				t.Errorf("day %d hour %d: not known %v, before the backtest %v", i, h, c.Unknown, before)
			}
		}
	}
	body := httptestGet(s, "/", "en")
	if strings.Contains(body, "A dash is an hour") {
		t.Error("the page explains a dash it has none of")
	}
	// Behind: the last run read to Sunday 06:20, so the hours since, that
	// one too, are not known, but for those with something in them.
	read := bat("2026-11-01", 6, 20)
	v = boardRead(t, s, nil, time.Time{}, read, false)
	for i := range v.Days {
		for h, c := range v.Days[i].Cells {
			if past := c.to.After(read); c.Firings == 0 && c.Excused == 0 && !c.Todo && c.Unknown != past {
				t.Errorf("behind: day %d hour %d: not known %v, past what was read %v", i, h, c.Unknown, past)
			}
		}
	}
	// And so on the page, once the server is behind.
	now := s.now()
	s.now = func() time.Time { return now.Add(4 * 24 * time.Hour) }
	if b := boardOf(t, s, "/"); !b.Behind || !b.Unknown || !cellOf(b, 5, 10).Unknown {
		t.Errorf("four days with no run, and the hours since are quiet: behind %v, unknown %v", b.Behind, b.Unknown)
	}
	if body := httptestGet(s, "/", "en"); !strings.Contains(body, "A dash is an hour") {
		t.Error("the page doesn't explain its dashes")
	}
}

// TestBoardList: the sentence's number opens the incidents it counts, those
// on in the last 7 days, whatever the period in the page's URL.
func TestBoardList(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	for _, q := range []string{"/?weeks=1", "/?weeks=12", "/", "/?team=checkout"} {
		b := boardOf(t, s, q)
		u, err := url.Parse(q)
		if err != nil {
			t.Fatal(err)
		}
		for state, n := range map[string]int{"": b.N.Total, "missed": b.N.Missed, "noisy": b.N.Noisy, "caught": b.N.Caught} {
			target := urlContext(u.Query()).Link("/incidents?days=7&state=" + state)
			v := viewOf(t, s, "incidents", target, s.incidentsPage).(incidentsView)
			got := 0
			for _, x := range v.Lines {
				if state != "" || x.Counts {
					got++
				}
			}
			if got != n || v.Days != 7 {
				t.Errorf("%s: %s lists %d, the board counts %d", q, target, got, n)
			}
		}
	}
	body := httptestGet(s, "/incidents?days=7&weeks=1&state=missed", "en")
	for _, want := range []string{"Those on at any time in the last 7 days", "Remove filter:</span>", "days=7&amp;"} {
		if !strings.Contains(strings.ReplaceAll(body, "Remove filter: The last 7 days", "Remove filter:</span>"), want) {
			t.Errorf("the list doesn't say or keep its 7 days: no %q", want)
		}
	}
	if strings.Contains(body, "This week so far, from") {
		t.Error("the list of 7 days says it is this week's")
	}
}

// TestBoardKept: the firings are read once for every reader, until some
// change.
func TestBoardKept(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := demoServer(t)
	a := boardOf(t, s, "/")
	// The board's span, beside the sheet's week, both kept.
	kept := func() []ledger.QuarterFirings {
		for _, k := range s.boardRows.kept {
			if k.from.Equal(s.boardFrom()) {
				return k.rows
			}
		}
		return nil
	}
	first := kept()
	boardOf(t, s, "/?team=checkout")
	if again := kept(); len(first) == 0 || len(again) == 0 || &first[0] != &again[0] {
		t.Error("the firings are read again though none changed")
	}
	if n := len(s.boardRows.kept); n != quarterSpans {
		t.Errorf("%d spans kept, want the board's and the week's", n)
	}
	at := bat("2026-11-03", 3, 5)
	if err := s.l.Record(ctx, ledger.Found{From: at, To: at.Add(time.Hour), Firings: []firing.Firing{{Rule: "HighCPU", Labels: map[string]string{"service": "new"}, Start: at, End: at.Add(time.Minute)}},
		Run: ledger.Run{Kind: "backfill", Started: at, Finished: at}}, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if b := boardOf(t, s, "/"); cellOf(b, 6, 3).Firings == cellOf(a, 6, 3).Firings && b.Firings == a.Firings {
		t.Errorf("a firing recorded since isn't on the board: %d", b.Firings)
	}
}

// TestBoardSky: night is the hours asleep, the settings' or the team's;
// none set, no night.
func TestBoardSky(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := demoServer(t)
	tl, err := s.tallies(ctx, weeks)
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.owners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	kinds := func(sky []boardSky) string {
		var b strings.Builder
		for _, h := range sky {
			switch h.Kind {
			case "night":
				b.WriteByte('n')
			case "dawn":
				b.WriteByte('d')
			case "dusk":
				b.WriteByte('u')
			default:
				b.WriteByte('.')
			}
		}
		return b.String()
	}
	icons := func(sky []boardSky) string {
		var out []string
		for _, h := range sky {
			if h.Icon != "" {
				out = append(out, h.Icon+strings.Repeat("", 0))
			}
		}
		return strings.Join(out, ",")
	}
	today := s.l.Day(s.now())
	// Asleep 22:00 to 08:00: the middle of 7:00 is asleep, of 8:00 isn't.
	sky := s.boardSky(tl, o, nil, today)
	if got, want := kinds(sky), "nnnnnnnd........"+"......"+"un"; got != want {
		t.Errorf("sky: %s, want %s", got, want)
	}
	if icons(sky) != "sun,moon" || sky[8].Icon != "sun" || sky[22].Icon != "moon" {
		t.Errorf("icons: %v", icons(sky))
	}
	// A team with hours of its own.
	tm := ledger.Team{Name: "night-owls", Rules: "^Nothing", SleepHours: "00:00-06:00", WorkHours: "10:00-18:00"}
	if _, err := s.l.PutTeam(ctx, tm, "ana"); err != nil {
		t.Fatal(err)
	}
	o, err = s.owners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	own, _ := o.team("night-owls")
	if got, want := kinds(s.boardSky(tl, o, &own, today)), "unnnnd"+strings.Repeat(".", 18); got != want {
		t.Errorf("the team's sky: %s, want %s", got, want)
	}
	// No hours of sleep set.
	plain, _ := server(t, nil)
	pt, err := plain.tallies(ctx, weeks)
	if err != nil {
		t.Fatal(err)
	}
	po, _ := plain.owners(ctx)
	none := plain.boardSky(pt, po, nil, today)
	if got := kinds(none); got != strings.Repeat(".", 24) || icons(none) != "" {
		t.Errorf("no hours of sleep, and a sky: %s %s", got, icons(none))
	}
	// The labels are every third hour, but where a sun or a moon stands.
	var labels []string
	for _, h := range none {
		if h.Label != "" {
			labels = append(labels, h.Label)
		}
	}
	if strings.Join(labels, ",") != "0,3,6,9,12,15,18,21" {
		t.Errorf("labels with no night: %v", labels)
	}
}

// TestBoardEmpty: a ledger with nothing in it has no board and keeps its
// one h1; one with firings has a board whose every hour is a cell.
func TestBoardEmpty(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	body := httptestGet(s, "/", "en")
	if strings.Contains(body, "board-card") || strings.Count(body, "<h1>") != 1 || !strings.Contains(body, "<h1>Nothing judged yet</h1>") {
		t.Errorf("an empty ledger: %s", body)
	}
	for _, p := range []string{"/", "/?team=checkout"} {
		body := httptestGet(demoServer(t), p, "en")
		if len(regexp.MustCompile(`<h1[ >]`).FindAllString(body, -1)) != 1 {
			t.Errorf("%s: more than one h1", p)
		}
		if got := strings.Count(body, `<ol class="hrs"`); got != boardDays {
			t.Errorf("%s: %d days", p, got)
		}
		if got := len(regexp.MustCompile(`<li class="cell t\d+`).FindAllString(body, -1)); got != 24*boardDays {
			t.Errorf("%s: %d hours", p, got)
		}
		for _, bad := range []string{` style=`, `<script`, ` onclick=`} {
			if strings.Contains(body, bad) {
				t.Errorf("%s has %q", p, bad)
			}
		}
	}
}

// TestBoardZones: a day of 23 or 25 hours has each of its hours once, an hour
// the clocks repeat holds both, and none is dropped or counted twice.
func TestBoardZones(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	for _, c := range []struct {
		name  string
		now   time.Time
		day   string
		hours int
		times []time.Time // each a firing; the zone is New York
		want  map[int]int // by hour of the clock
		first string      // of the repeated hour, or the hour after a skip
	}{
		{"the clocks go back", bat("2026-11-03", 12, 0), "2026-11-01", 25,
			// 01:30 EDT, 01:30 EST, 02:30 EST, and 00:10 EDT.
			[]time.Time{bat("2026-11-01", 5, 30), bat("2026-11-01", 6, 30), bat("2026-11-01", 7, 30), bat("2026-11-01", 4, 10)}, map[int]int{0: 1, 1: 2, 2: 1}, "2026-11-01T01:00"},
		{"the clocks go forward", bat("2026-03-10", 12, 0), "2026-03-08", 23,
			// 01:59 EST, 03:00 EDT, 03:30 EDT.
			[]time.Time{bat("2026-03-08", 6, 59), bat("2026-03-08", 7, 0), bat("2026-03-08", 7, 30)}, map[int]int{1: 1, 3: 2}, "2026-03-08T03:00"},
	} {
		s, _ := server(t, func(cfg *Config) { cfg.Loc = ny })
		s.now = func() time.Time { return c.now }
		raw := ""
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
		var fs []firing.Firing
		for _, ts := range c.times {
			fs = append(fs, firing.Firing{Rule: "Errors", Labels: map[string]string{"service": "checkout"}, Start: ts, End: ts.Add(time.Minute)})
		}
		from := c.now.Add(-8 * 24 * time.Hour)
		if err := s.l.Record(ctx, ledger.Found{From: from, To: c.now, Firings: fs, Run: ledger.Run{Kind: "backfill", Started: from, Finished: from}}, s.cfg.Options); err != nil {
			t.Fatal(err)
		}
		v := boardCall(t, s, nil, time.Time{}, false)
		i := -1
		for k, d := range v.Days {
			if d.midnight.In(ny).Format("2006-01-02") == c.day {
				i = k
			}
		}
		if i < 0 {
			t.Fatalf("%s: the day isn't among the seven", c.name)
		}
		// The day's hours, as the clocks had them.
		d := v.Days[i]
		clock := 0
		for a := d.midnight; a.Before(d.to); a = a.Add(time.Hour) {
			clock++
		}
		if clock != c.hours {
			t.Errorf("%s: the day has %d hours, want %d", c.name, clock, c.hours)
		}
		if len(d.Cells) != 24 {
			t.Errorf("%s: %d cells", c.name, len(d.Cells))
		}
		var total int
		for h, cell := range d.Cells {
			total += cell.Firings
			if cell.Firings != c.want[h] {
				t.Errorf("%s: hour %d has %d firings, want %d", c.name, h, cell.Firings, c.want[h])
			}
		}
		if total != len(c.times) || v.Firings != len(c.times) {
			t.Errorf("%s: %d firings in the day and %d on the board, of %d: one is dropped or counted twice", c.name, total, v.Firings, len(c.times))
		}
		// The report, which counts the same firings, agrees.
		if rep := reportFor(t, s, v); len(rep.Firings) != len(c.times) {
			t.Errorf("%s: the report has %d", c.name, len(rep.Firings))
		}
		switch {
		case c.hours == 25:
			rep := d.Cells[1]
			if rep.to.Sub(rep.from) != 2*time.Hour {
				t.Errorf("%s: the repeated hour spans %v, not both", c.name, rep.to.Sub(rep.from))
			}
			u, err := url.Parse(rep.Href)
			if err != nil || u.Query().Get("from") != "2026-11-01T01:00" || u.Query().Get("to") != "2026-11-01T02:00" {
				t.Errorf("%s: its link %q", c.name, rep.Href)
			}
			if !strings.Contains(rep.Name, "2 firings") {
				t.Errorf("%s: its name %q", c.name, rep.Name)
			}
		default:
			skipped := d.Cells[2]
			if !skipped.from.IsZero() || skipped.Href != "" || skipped.Firings != 0 {
				t.Errorf("%s: the hour the clocks skipped has something: %+v", c.name, skipped)
			}
			if u, _ := url.Parse(d.Cells[3].Href); u == nil || u.Query().Get("from") != c.first {
				t.Errorf("%s: the hour after's link %q", c.name, d.Cells[3].Href)
			}
		}
		// An incident on across the change is one capsule, no hour lost.
		x := inc("across", c.times[0].Add(-30*time.Minute), c.times[0].Add(2*time.Hour), "Errors")
		w := boardCall(t, s, []ledger.Incident{x}, time.Time{}, false)
		var n, begins, ends int
		for _, cell := range w.Days[i].Cells {
			for _, k := range cell.Caps {
				n++
				if k.First {
					begins++
				}
				if k.Last {
					ends++
				}
			}
		}
		if n < 2 || begins != 1 || ends != 1 {
			t.Errorf("%s: an incident on across the change is drawn in %d hours, begun %d times and ended %d", c.name, n, begins, ends)
		}
		// And the hours of every day are each once on the page.
		body := httptestGet(s, "/", "en")
		if got := len(regexp.MustCompile(`<li class="cell t\d+`).FindAllString(body, -1)); got != 24*boardDays {
			t.Errorf("%s: %d cells on the page", c.name, got)
		}
	}
}

// TestBoardLinksOpenTheirHour: on a day the clocks change, east and west of
// UTC and by half an hour, what an hour's link opens is what the hour counts.
func TestBoardLinksOpenTheirHour(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	for _, c := range []struct{ zone, day string }{
		{"America/New_York", "2026-11-01"}, {"America/New_York", "2026-03-08"}, {"Europe/Berlin", "2026-10-25"}, {"Europe/Berlin", "2026-03-29"},
		{"Europe/London", "2026-10-25"}, {"Australia/Sydney", "2026-04-05"}, {"Australia/Lord_Howe", "2026-04-05"}, {"Australia/Lord_Howe", "2026-10-04"},
		{"Pacific/Chatham", "2026-04-05"}, {"Asia/Kathmandu", "2026-10-25"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Skip(err)
		}
		day, err := time.ParseInLocation("2006-01-02", c.day, loc)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := server(t, func(cfg *Config) { cfg.Loc = loc })
		now := day.Add(60 * time.Hour)
		s.now = func() time.Time { return now }
		raw := ""
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
		var fs []firing.Firing
		var times []time.Time
		for at := day.Add(5 * time.Minute); at.Before(day.Add(8 * time.Hour)); at = at.Add(10 * time.Minute) {
			times = append(times, at)
			fs = append(fs, firing.Firing{Rule: "Errors", Labels: map[string]string{"service": "checkout"}, Start: at, End: at.Add(time.Minute)})
		}
		from := now.Add(-8 * 24 * time.Hour)
		if err := s.l.Record(ctx, ledger.Found{From: from, To: now, Firings: fs, Run: ledger.Run{Kind: "backfill", Started: from, Finished: from}}, s.cfg.Options); err != nil {
			t.Fatal(err)
		}
		v := boardCall(t, s, nil, time.Time{}, false)
		if v.Firings != len(times) {
			t.Errorf("%s %s: %d firings on the board, of %d", c.zone, c.day, v.Firings, len(times))
		}
		for _, d := range v.Days {
			for h, cell := range d.Cells {
				if cell.Firings == 0 {
					continue
				}
				u, err := url.Parse(cell.Href)
				if err != nil {
					t.Fatal(err)
				}
				a, ok, err := s.rangeOf(u.Query(), s.cfg.Options, nil, time.Time{})
				if err != nil || !ok {
					t.Fatalf("%s %s: hour %d's link %q isn't read: %v", c.zone, c.day, h, cell.Href, err)
				}
				var in int
				for _, at := range times {
					if !at.Before(a.from) && at.Before(a.to) {
						in++
					}
				}
				// Where the clocks go back at a quarter to, an hour comes
				// in two parts, and its link opens what is between them too.
				if in != cell.Firings && !(c.zone == "Pacific/Chatham" && (h == 2 || h == 3) && in > cell.Firings) {
					t.Errorf("%s %s: hour %d has %d firings, and its link %q opens %d", c.zone, c.day, h, cell.Firings, cell.Href, in)
				}
			}
		}
	}
}

// TestBoardHourOpens: every hour with something in it opens a pop-up of its
// own, which names the rules that fired, their firings adding up to the
// hour's with those left out counted, the incidents that were on, and links
// to each; an hour with an incident alone says no alert fired.
func TestBoardHourOpens(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	body := httptestGet(s, "/", "en")
	b := boardOf(t, s, "/")
	seen, alone, on := map[string]bool{}, 0, 0
	for _, d := range b.Days {
		for h, c := range d.Cells {
			if c.Href == "" {
				if c.ID != "" {
					t.Errorf("%s %d: an empty hour opens", d.Name, h)
				}
				continue
			}
			if c.ID == "" || seen[c.ID] {
				t.Fatalf("%s %d: the pop-up's id is %q", d.Name, h, c.ID)
			}
			seen[c.ID] = true
			if n := strings.Count(body, `popovertarget="`+c.ID+`" aria-label=`); n != 1 {
				t.Errorf("%s: %d buttons open it", c.ID, n)
			}
			_, pop, ok := strings.Cut(body, `id="`+c.ID+`" role="dialog"`)
			if !ok {
				t.Fatalf("%s: no pop-up", c.ID)
			}
			pop, _, _ = strings.Cut(pop, "</div>\n</li>")
			pop, _, _ = strings.Cut(pop, `<div popover`)
			sum := 0
			for _, r := range c.Rules {
				sum += r.N
				if !strings.Contains(pop, `href="/rules/`+url.PathEscape(r.Name)) {
					t.Errorf("%s: no link to %s", c.ID, r.Name)
				}
			}
			if fired := c.Firings + c.Excused; sum > fired || c.RulesMore == 0 && sum != fired {
				t.Errorf("%s: the rules' firings are %d, the hour's %d", c.ID, sum, fired)
			}
			if len(c.Rules) > hourRules || len(c.On) > hourOn {
				t.Errorf("%s: names %d rules and %d incidents", c.ID, len(c.Rules), len(c.On))
			}
			if (c.FiringsHref != "") != (c.Firings+c.Excused > 0) || c.FiringsHref != "" && !strings.Contains(pop, "See them in the alert history") {
				t.Errorf("%s: %d firings, and the link to them is %q", c.ID, c.Firings, c.FiringsHref)
			}
			if c.FiringsHref == "" {
				alone++
				if !strings.Contains(pop, "No alert fired.") {
					t.Errorf("%s: doesn't say no alert fired: %s", c.ID, pop)
				}
			}
			for _, x := range c.On {
				on++
				if !strings.Contains(pop, `href="/incidents/`+url.PathEscape(x.ID)) || !strings.Contains(pop, x.Word) {
					t.Errorf("%s: the incident %s isn't in it", c.ID, x.ID)
				}
			}
			if (len(c.On) > 0) != (len(c.Caps) > 0) {
				t.Errorf("%s: %d incidents, %d capsules", c.ID, len(c.On), len(c.Caps))
			}
		}
	}
	if len(seen) == 0 || alone == 0 || on == 0 {
		t.Fatalf("the demo has %d hours, %d with an incident alone, %d incidents", len(seen), alone, on)
	}
	// A card's stones open the firings they are: a backtest's, its rule's of
	// the week backtested.
	if !regexp.MustCompile(`class="track-link" href="/firings\?from=[^"]*rule=CheckoutLatencyP99[^"]*to=`).MatchString(body) {
		t.Error("a card's stones don't open its rule's firings of the week backtested")
	}
}

// TestBoardHourUnread: an incident in an hour no run backtested doesn't say
// that no alert fired, which nobody knows.
func TestBoardHourUnread(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	incs, err := s.l.Incidents(context.Background(), s.boardFrom(), s.now(), false)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, unread := range []bool{false, true} {
		from := s.boardFrom().Add(-24 * time.Hour)
		if unread {
			from = s.now()
		}
		for _, d := range boardCall(t, s, incs, from, true).Days {
			for h, c := range d.Cells {
				if len(c.On) == 0 {
					continue
				}
				n++
				if c.Unread != unread || c.Unknown {
					t.Errorf("%s %d: unread %v, not known %v; want %v, false", d.Name, h, c.Unread, c.Unknown, unread)
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no incident on the board")
	}
}

// TestBoardClassesItsOwn: a class the board's part of the stylesheet names
// on its own (".board-hours span") is no other page's: the board once named
// its row of hours as alert history names its chart, and the chart shrank
// to an icon's size.
func TestBoardClassesItsOwn(t *testing.T) {
	parallel(t)
	css, err := os.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	_, part, ok := strings.Cut(string(css), "/* The page leads with the sentence")
	if !ok {
		t.Fatal("the board's part of the stylesheet isn't found")
	}
	part = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString("/*"+part, "")
	own := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)(?:^|[,{}])\s*\.([a-z][\w-]*)`).FindAllStringSubmatch(part, -1) {
		own[m[1]] = true
	}
	if !own["board-hours"] || !own["cell"] || !own["tip"] {
		t.Fatalf("the board's classes aren't read: %v", own)
	}
	files, err := filepath.Glob("templates/*.html")
	if err != nil || len(files) < 10 {
		t.Fatalf("%d templates: %v", len(files), err)
	}
	attr := regexp.MustCompile(`class="([^"]*)"`)
	word := regexp.MustCompile(`[a-z][\w-]*`)
	for _, f := range files {
		if filepath.Base(f) == "overview.html" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range attr.FindAllStringSubmatch(string(b), -1) {
			for _, w := range word.FindAllString(m[1], -1) {
				if own[w] {
					t.Errorf("%s has class %q, which the board's stylesheet draws: %s", f, w, m[0])
				}
			}
		}
	}
}
