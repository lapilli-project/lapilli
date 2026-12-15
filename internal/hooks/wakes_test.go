package hooks

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func ask(w *Wakes, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	w.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestWakesAnswersTheIdsInTheOrderKeptEachOnceAndEmptiesTheSet(t *testing.T) {
	w := NewWakes(10)
	for _, id := range []string{"42", "{b5a8c0de-0000-4000-8000-0000000000ab}", "7", "42", "3f1c2d4e-0000-4000-8000-00000000abcd"} {
		w.Add(id)
	}
	rec := ask(w, "GET", "/wakes")
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	want := "42\n{b5a8c0de-0000-4000-8000-0000000000ab}\n7\n3f1c2d4e-0000-4000-8000-00000000abcd\n"
	if got := rec.Body.String(); got != want {
		t.Errorf("body %q, want %q", got, want)
	}
	for k, v := range map[string]string{"Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff"} {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s: %q, want %q", k, got, v)
		}
	}
	if len(rec.Header()) != 3 {
		t.Errorf("headers %v: want the three alone", rec.Header())
	}
	if rec := ask(w, "GET", "/wakes"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("a second ask: %d %q: want an empty body", rec.Code, rec.Body.String())
	}
	if w.Waiting() != 0 || w.Asked() != 2 {
		t.Errorf("waiting %d, asked %d", w.Waiting(), w.Asked())
	}
	// Kept again after it was taken.
	if !w.Add("42") {
		t.Errorf("an id taken out can't be kept again")
	}
}

func TestWakesMethodsPathsQueryAndBody(t *testing.T) {
	w := NewWakes(10)
	w.Add("1")
	for _, tc := range []struct {
		method, target string
		code           int
	}{{"POST", "/wakes", 405}, {"PUT", "/wakes", 405}, {"HEAD", "/wakes", 405}, {"GET", "/", 404}, {"GET", "/wakes/", 404}, {"GET", "/v1/wakes", 404}, {"GET", "/wakes?all=1", 400}} {
		if rec := ask(w, tc.method, tc.target); rec.Code != tc.code {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.target, rec.Code, tc.code)
		}
	}
	if w.Waiting() != 1 {
		t.Errorf("a refused ask took the wakes")
	}
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/wakes", strings.NewReader("x"))
	w.ServeHTTP(rec, r)
	if rec.Code != 400 || w.Waiting() != 1 {
		t.Errorf("an ask with a body: %d", rec.Code)
	}
}

func TestWakesHoldsNoMoreIdsThanItWasGiven(t *testing.T) {
	w := NewWakes(3)
	for i := 1; i <= 5; i++ {
		got := w.Add(fmt.Sprint(i))
		if got != (i <= 3) {
			t.Errorf("Add(%d) = %v", i, got)
		}
	}
	if w.Add("1") {
		t.Errorf("an id waiting was kept again")
	}
	if n := strings.Count(ask(w, "GET", "/wakes").Body.String(), "\n"); n != 3 {
		t.Errorf("%d lines, want 3", n)
	}
	if got := NewWakes(1000); got.most != MostWakes {
		t.Errorf("most %d, want %d", got.most, MostWakes)
	}
}

func TestWakesKeepsNoIdOutsideTheForms(t *testing.T) {
	w := NewWakes(100)
	for _, id := range []string{"", "a", "-1", "1 2", "1\n", "$(x)", "{}", "{ABC}", "{abc", strings.Repeat("1", 21), "3F1C2D4E-0000-4000-8000-00000000ABCD", "3f1c2d4e-0000-4000-8000-00000000abc", "{" + strings.Repeat("a", 65) + "}"} {
		if w.Add(id) {
			t.Errorf("%q was kept", id)
		}
	}
	for _, id := range []string{"1", strings.Repeat("9", 20), "{" + strings.Repeat("a", 64) + "}", "3f1c2d4e-0000-4000-8000-00000000abcd"} {
		if !w.Add(id) {
			t.Errorf("%q wasn't kept", id)
		}
	}
}

func TestTwoAsksAtOnceShareNoId(t *testing.T) {
	w := NewWakes(100)
	for i := 1; i <= 100; i++ {
		w.Add(fmt.Sprint(i))
	}
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = ask(w, "GET", "/wakes").Body.String()
		}()
	}
	wg.Wait()
	seen := map[string]int{}
	for _, b := range got {
		for _, l := range strings.Split(strings.TrimSuffix(b, "\n"), "\n") {
			if l != "" {
				seen[l]++
			}
		}
	}
	if len(seen) != 100 {
		t.Errorf("%d ids answered, want 100", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("%s answered %d times", id, n)
		}
	}
}

func TestAWakesBodyIsUnderTheWatchsBound(t *testing.T) {
	w := NewWakes(100)
	for i := 0; i < 100; i++ {
		w.Add(fmt.Sprintf("{%s}", strings.Repeat("a", 64)[:63]+fmt.Sprint(i%10))) // 100 ids, most the same
	}
	for i := 0; i < 100; i++ {
		w.Add(fmt.Sprintf("%020d", 0)[:19] + fmt.Sprint(1+i%9))
	}
	var _ http.Handler = w
	if n := ask(w, "GET", "/wakes").Body.Len(); n > 7*1024 {
		t.Errorf("%d bytes", n)
	}
}
