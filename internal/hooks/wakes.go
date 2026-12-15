package hooks

import (
	"net/http"
	"strings"
	"sync"
)

// MostWakes is the most ids /wakes ever answers: the watch's most entries.
const MostWakes = 100

// Wakes is the set /wakes answers: the ids of the repositories the watch is
// to look at again, in the order they were first kept.
type Wakes struct {
	most  int
	mu    sync.Mutex
	ids   []string
	set   map[string]struct{}
	asked uint64
}

// NewWakes is a set of at most `most` ids (and never more than MostWakes).
func NewWakes(most int) *Wakes {
	if most > MostWakes {
		most = MostWakes
	}
	return &Wakes{most: most, set: map[string]struct{}{}}
}

// Add keeps id, false when it is waiting already, the set is full, or id
// isn't written as the watch keeps one.
func (w *Wakes) Add(id string) bool {
	if !ValidID(id) {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.set[id]; ok || len(w.ids) >= w.most {
		return false
	}
	w.set[id] = struct{}{}
	w.ids = append(w.ids, id)
	return true
}

// Waiting is how many ids are waiting.
func (w *Wakes) Waiting() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.ids)
}

// Asked is how many times /wakes was asked and answered.
func (w *Wakes) Asked() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.asked
}

// take empties the set, giving what it held.
func (w *Wakes) take() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked++
	ids := w.ids
	w.ids, w.set = nil, map[string]struct{}{}
	return ids
}

// ServeHTTP is GET /wakes, byte for byte as docs/design/hooks.md has it:
// 200, text/plain, no-store, nosniff; the ids waiting, each once and
// followed by a line feed, taken out as the answer is made.
func (w *Wakes) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path != "/wakes":
		http.NotFound(rw, r)
		return
	case r.Method != http.MethodGet:
		rw.Header().Set("Allow", "GET")
		http.Error(rw, "method not allowed", http.StatusMethodNotAllowed)
		return
	case r.URL.RawQuery != "" || r.ContentLength != 0:
		http.Error(rw, "bad request", http.StatusBadRequest)
		return
	}
	var b strings.Builder
	for _, id := range w.take() {
		b.WriteString(id)
		b.WriteByte('\n')
	}
	h := rw.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	rw.WriteHeader(http.StatusOK)
	_, _ = rw.Write([]byte(b.String()))
}
