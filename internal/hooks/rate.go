package hooks

import (
	"sync"
	"time"
)

const (
	// MostUsers is how many chat users a Rate keeps.
	MostUsers = 4096
	userBurst = 3
)

type bucket struct {
	tokens float64
	at     time.Time
}

// Rate bounds the chat command's answers, by the clock given: perSecond in
// all (and twice that at once), and one a second a chat user (three at
// once), in a table of MostUsers users. A user new to a full table gets
// none: a user whose bucket has filled again is as good as none, and is
// the first to go.
type Rate struct {
	per   float64
	mu    sync.Mutex
	all   bucket
	users map[string]*bucket
}

// NewRate is a Rate of perSecond answers a second.
func NewRate(perSecond int) *Rate {
	if perSecond < 1 {
		perSecond = 1
	}
	return &Rate{per: float64(perSecond), users: map[string]*bucket{}}
}

// fill brings b to now, at rate a second and no more than burst.
func (b *bucket) fill(now time.Time, rate, burst float64) {
	if b.at.IsZero() {
		b.tokens, b.at = burst, now
		return
	}
	if d := now.Sub(b.at); d > 0 {
		b.tokens += d.Seconds() * rate
		if b.tokens > burst {
			b.tokens = burst
		}
		b.at = now
	}
}

// Allow is whether user may be answered at now; it counts the answer.
func (r *Rate) Allow(user string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	allBurst := 2 * r.per
	r.all.fill(now, r.per, allBurst)
	u, known := r.users[user]
	if !known {
		if len(r.users) >= MostUsers {
			for k, v := range r.users {
				v.fill(now, 1, userBurst)
				if v.tokens >= userBurst {
					delete(r.users, k)
				}
			}
			if len(r.users) >= MostUsers {
				return false
			}
		}
		u = &bucket{}
	}
	u.fill(now, 1, userBurst)
	if r.all.tokens < 1 || u.tokens < 1 {
		return false
	}
	r.all.tokens--
	u.tokens--
	r.users[user] = u
	return true
}
