package auth

import (
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	lockoutWindow        = 15 * time.Minute
	userFailureThreshold = 5
	addrFailureThreshold = 20
	initialLockout       = time.Minute
	maxLockout           = 15 * time.Minute
	lockoutPruneInterval = time.Minute
	knownAddressLifetime = 30 * 24 * time.Hour
	busyWait             = time.Second
)

type attemptRecord struct {
	failures     []time.Time
	pending      int
	lockedUntil  time.Time
	lockDuration time.Duration
}

type loginLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	users     map[string]*attemptRecord
	addrs     map[string]*attemptRecord
	known     map[string]time.Time
	lastPrune time.Time
}

type loginAttempt struct {
	limiter *loginLimiter
	user    string
	addr    string
	source  string
	done    bool
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{
		now:   time.Now,
		users: make(map[string]*attemptRecord),
		addrs: make(map[string]*attemptRecord),
		known: make(map[string]time.Time),
	}
}

func (l *loginLimiter) begin(username, addr string) (*loginAttempt, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.pruneLocked(now)
	source := username + "\x00" + addr
	user := username
	if seen, ok := l.known[source]; ok && now.Sub(seen) < knownAddressLifetime {
		user = source
	}
	wait := max(waitFor(l.users[user], now, userFailureThreshold), waitFor(l.addrs[addr], now, addrFailureThreshold))
	if wait > 0 {
		return nil, wait
	}
	reserve(l.users, user)
	reserve(l.addrs, addr)
	return &loginAttempt{limiter: l, user: user, addr: addr, source: source}, 0
}

func (a *loginAttempt) finish(record func(now time.Time)) {
	a.limiter.mu.Lock()
	defer a.limiter.mu.Unlock()
	if a.done {
		return
	}
	a.done = true
	release(a.limiter.users, a.user)
	release(a.limiter.addrs, a.addr)
	if record != nil {
		record(a.limiter.now())
	}
}

func (a *loginAttempt) cancel() {
	a.finish(nil)
}

func (a *loginAttempt) fail() {
	a.finish(func(now time.Time) {
		recordFailure(a.limiter.users, a.user, now, userFailureThreshold)
		recordFailure(a.limiter.addrs, a.addr, now, addrFailureThreshold)
	})
}

func (a *loginAttempt) succeed() {
	a.finish(func(now time.Time) {
		if rec := a.limiter.users[a.user]; rec != nil {
			rec.failures, rec.lockDuration, rec.lockedUntil = nil, 0, time.Time{}
		}
		a.limiter.known[a.source] = now
	})
}

func waitFor(rec *attemptRecord, now time.Time, threshold int) time.Duration {
	if rec == nil {
		return 0
	}
	if rec.lockedUntil.After(now) {
		return rec.lockedUntil.Sub(now)
	}
	allowed := threshold - len(recentFailures(rec.failures, now))
	if rec.lockDuration > 0 {
		allowed = 1
	}
	if rec.pending > 0 && rec.pending >= allowed {
		return busyWait
	}
	return 0
}

func reserve(records map[string]*attemptRecord, key string) {
	if key == "" {
		return
	}
	rec := records[key]
	if rec == nil {
		rec = &attemptRecord{}
		records[key] = rec
	}
	rec.pending++
}

func release(records map[string]*attemptRecord, key string) {
	if rec := records[key]; rec != nil && rec.pending > 0 {
		rec.pending--
	}
}

func recordFailure(records map[string]*attemptRecord, key string, now time.Time, threshold int) {
	if key == "" {
		return
	}
	rec := records[key]
	if rec == nil {
		rec = &attemptRecord{}
		records[key] = rec
	}
	rec.failures = append(recentFailures(rec.failures, now), now)
	if rec.lockDuration == 0 && len(rec.failures) < threshold {
		return
	}
	switch {
	case rec.lockDuration == 0:
		rec.lockDuration = initialLockout
	case rec.lockDuration*2 > maxLockout:
		rec.lockDuration = maxLockout
	default:
		rec.lockDuration *= 2
	}
	rec.lockedUntil = now.Add(rec.lockDuration)
}

func recentFailures(failures []time.Time, now time.Time) []time.Time {
	cutoff := now.Add(-lockoutWindow)
	kept := failures[:0]
	for _, f := range failures {
		if !f.Before(cutoff) {
			kept = append(kept, f)
		}
	}
	return kept
}

func (l *loginLimiter) pruneLocked(now time.Time) {
	if now.Sub(l.lastPrune) < lockoutPruneInterval {
		return
	}
	l.lastPrune = now
	for _, records := range []map[string]*attemptRecord{l.users, l.addrs} {
		for key, rec := range records {
			rec.failures = recentFailures(rec.failures, now)
			if len(rec.failures) == 0 && rec.pending == 0 && !rec.lockedUntil.After(now) {
				delete(records, key)
			}
		}
	}
	for key, seen := range l.known {
		if now.Sub(seen) >= knownAddressLifetime {
			delete(l.known, key)
		}
	}
}

func retrySeconds(wait time.Duration) int {
	return int(math.Ceil(wait.Seconds()))
}

func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}
