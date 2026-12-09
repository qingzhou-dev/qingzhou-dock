package server

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxLoginFailures = 5
	defaultLoginFailWindow  = 10 * time.Minute
	defaultLoginLockDur     = 10 * time.Minute
	maxTrackedLoginIPs      = 2000
)

type loginAttemptState struct {
	failures    int
	firstFailAt time.Time
	lockedUntil time.Time
	lastSeenAt  time.Time
}

// loginGuard limits consecutive failed login attempts per client IP and locks the IP on repeated failures.
type loginGuard struct {
	mu          sync.Mutex
	attempts    map[string]*loginAttemptState
	maxFailures int
	failWindow  time.Duration
	lockDur     time.Duration
	now         func() time.Time
}

func newLoginGuard() *loginGuard {
	return &loginGuard{
		attempts:    make(map[string]*loginAttemptState),
		maxFailures: defaultMaxLoginFailures,
		failWindow:  defaultLoginFailWindow,
		lockDur:     defaultLoginLockDur,
		now:         time.Now,
	}
}

func (g *loginGuard) check(ip string) (locked bool, retryAfter time.Duration) {
	if g == nil {
		return false, 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	st, ok := g.attempts[ip]
	if !ok {
		return false, 0
	}
	now := g.now()
	if !st.lockedUntil.IsZero() {
		if now.Before(st.lockedUntil) {
			return true, st.lockedUntil.Sub(now)
		}
		delete(g.attempts, ip)
		return false, 0
	}
	if !st.firstFailAt.IsZero() && now.Sub(st.firstFailAt) >= g.failWindow {
		delete(g.attempts, ip)
		return false, 0
	}
	return false, 0
}

func (g *loginGuard) recordFailure(ip string) (lockedNow bool, remaining int, retryAfter time.Duration) {
	if g == nil {
		return false, defaultMaxLoginFailures, 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now()
	if len(g.attempts) >= maxTrackedLoginIPs {
		g.pruneLocked(now)
	}

	st, ok := g.attempts[ip]
	if !ok {
		st = &loginAttemptState{firstFailAt: now}
		g.attempts[ip] = st
	} else if !st.lockedUntil.IsZero() {
		if now.Before(st.lockedUntil) {
			return true, 0, st.lockedUntil.Sub(now)
		}
		st.failures = 0
		st.firstFailAt = now
		st.lockedUntil = time.Time{}
	} else if !st.firstFailAt.IsZero() && now.Sub(st.firstFailAt) >= g.failWindow {
		st.failures = 0
		st.firstFailAt = now
	}

	st.failures++
	st.lastSeenAt = now
	if st.failures >= g.maxFailures {
		st.lockedUntil = now.Add(g.lockDur)
		return true, 0, g.lockDur
	}
	return false, g.maxFailures - st.failures, 0
}

func (g *loginGuard) recordSuccess(ip string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.attempts, ip)
}

func (g *loginGuard) pruneLocked(now time.Time) {
	maxIdle := g.failWindow
	if g.lockDur > maxIdle {
		maxIdle = g.lockDur
	}
	for k, st := range g.attempts {
		if !st.lockedUntil.IsZero() {
			if !now.Before(st.lockedUntil) {
				delete(g.attempts, k)
			}
			continue
		}
		if now.Sub(st.lastSeenAt) >= maxIdle {
			delete(g.attempts, k)
		}
	}
}

func normalizeLoginIP(r *http.Request) string {
	raw := strings.TrimSpace(clientIP(r))
	if raw == "" {
		return "unknown"
	}
	if host, _, err := net.SplitHostPort(raw); err == nil && host != "" {
		raw = host
	}
	if parsed := net.ParseIP(raw); parsed != nil {
		// For IPv6, use the /64 prefix as the key so all addresses from the same
		// subnet share the same rate limit (prevents IPv4/IPv6 bypass).
		if parsed.To4() == nil && parsed.To16() != nil {
			prefix := parsed.Mask(net.CIDRMask(64, 128)).String()
			return prefix + "/64"
		}
		return parsed.String()
	}
	// If upstream proxy header wasn't a valid IP literal, fall back to RemoteAddr.
	addr := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "" {
		addr = host
	}
	if parsed := net.ParseIP(addr); parsed != nil {
		if parsed.To4() == nil && parsed.To16() != nil {
			prefix := parsed.Mask(net.CIDRMask(64, 128)).String()
			return prefix + "/64"
		}
		return parsed.String()
	}
	if addr != "" {
		return addr
	}
	return "unknown"
}

func retryAfterSeconds(d time.Duration) int {
	if d <= 0 {
		return 1
	}
	secs := int(d / time.Second)
	if d%time.Second != 0 {
		secs++
	}
	if secs < 1 {
		return 1
	}
	return secs
}

func formatDurationZH(d time.Duration) string {
	secs := retryAfterSeconds(d)
	if secs >= 60 {
		mins := secs / 60
		rem := secs % 60
		if rem == 0 {
			return fmt.Sprintf("%d 分钟", mins)
		}
		return fmt.Sprintf("%d 分 %d 秒", mins, rem)
	}
	return fmt.Sprintf("%d 秒", secs)
}
