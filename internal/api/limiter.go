package api

import (
	"strings"
	"sync"
	"time"
)

// Sign-in limits. A username (case-insensitive, as usernames are) is locked
// after maxFailsPerUser failures, a client address after maxFailsPerAddr; the
// address allowance is larger because several people can share one (a NAT, or
// a proxy on another host, see clientinfo.go). A lockout lasts lockoutFor.
// Failures older than failWindow are forgotten, so a slow trickle of typos
// never locks anyone.
const (
	maxFailsPerUser = 5
	maxFailsPerAddr = 20
	failWindow      = 15 * time.Minute
	lockoutFor      = 15 * time.Minute
	// maxTracked bounds memory: usernames are attacker-chosen, so without a cap
	// a flood of distinct names would grow the map without end.
	maxTracked = 10000
)

type attempts struct {
	fails       int
	first       time.Time // start of the current failure window
	lockedUntil time.Time
}

// loginLimiter is an in-memory limiter for failed sign-ins. State is lost on
// restart on purpose (nothing in the database, and a restart is a rare event
// next to the lockout length).
type loginLimiter struct {
	mu sync.Mutex
	m  map[string]*attempts
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{m: map[string]*attempts{}} }

func nameKey(username string) string {
	return "u:" + strings.ToLower(strings.TrimSpace(username))
}
func addrKey(addr string) string { return "a:" + addr }

// blocked returns how long until a sign-in for this username from this
// address may be tried, or 0 when it may be tried now.
func (l *loginLimiter) blocked(now time.Time, username, addr string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	var wait time.Duration
	for _, k := range []string{nameKey(username), addrKey(addr)} {
		if a := l.m[k]; a != nil && a.lockedUntil.After(now) {
			wait = max(wait, a.lockedUntil.Sub(now))
		}
	}
	return wait
}

// fail records a failed sign-in against the username and the address.
func (l *loginLimiter) fail(now time.Time, username, addr string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.record(now, nameKey(username), maxFailsPerUser)
	l.record(now, addrKey(addr), maxFailsPerAddr)
}

// succeed resets the username's counter. The address's counter is kept (it
// ages out): resetting it would let someone with one valid account spray
// guesses at other usernames, signing in between batches.
func (l *loginLimiter) succeed(username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, nameKey(username))
}

func (l *loginLimiter) record(now time.Time, key string, limit int) {
	a := l.m[key]
	if a == nil {
		l.makeRoom(now)
		a = &attempts{first: now}
		l.m[key] = a
	}
	if now.Sub(a.first) > failWindow && !a.lockedUntil.After(now) {
		*a = attempts{first: now}
	}
	a.fails++
	if a.fails >= limit {
		a.lockedUntil = now.Add(lockoutFor)
		// Count afresh after the lockout instead of re-locking on the first
		// failure that follows it.
		a.fails = 0
		a.first = a.lockedUntil
	}
}

// makeRoom drops expired entries when the map is full, then the oldest if it
// still is. Dropping a live entry only forgets some failures; it never
// refuses a sign-in.
func (l *loginLimiter) makeRoom(now time.Time) {
	if len(l.m) < maxTracked {
		return
	}
	var oldestKey string
	var oldest time.Time
	for k, a := range l.m {
		if !a.lockedUntil.After(now) && now.Sub(a.first) > failWindow {
			delete(l.m, k)
			continue
		}
		if oldestKey == "" || a.first.Before(oldest) {
			oldestKey, oldest = k, a.first
		}
	}
	if len(l.m) >= maxTracked && oldestKey != "" {
		delete(l.m, oldestKey)
	}
}
