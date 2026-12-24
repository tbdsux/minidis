package client

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxTrackedBuckets is how many buckets are kept before expired ones are dropped.
// Every interaction token gets its own webhook bucket, so the map would otherwise grow forever.
const maxTrackedBuckets = 2048

// globalRequestsPerSecond is Discord's global limit for a bot, which the
// limiter keeps to ahead of time.
const globalRequestsPerSecond = 50.0

type bucket struct {
	// gate serializes requests in this bucket and is held across the HTTP call,
	// so requests sharing a bucket are sent one at a time even when Discord
	// would allow several at once. That keeps the limiter simple and never
	// overshoots a bucket; it only costs latency on a busy route.
	// It is a channel rather than a mutex so that waiting for it obeys ctx.
	gate chan struct{}

	// guarded by rateLimiter.mu
	limited   bool
	remaining int
	reset     time.Time
}

// rateLimiter follows the X-RateLimit-* headers. Routes start in their own
// bucket and move to the shared one once Discord reports its bucket ID.
type rateLimiter struct {
	mu          sync.Mutex
	buckets     map[string]*bucket
	routes      map[string]string
	globalUntil time.Time
	globalNext  time.Time // when the global limit next has room; see reserveGlobal
	globalRate  float64   // requests per second allowed by the global limit; set before use
	sweepAt     int       // the map size that triggers the next sweep
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{
		buckets:    map[string]*bucket{},
		routes:     map[string]string{},
		globalRate: globalRequestsPerSecond,
	}
}

func (l *rateLimiter) bucketFor(route string) *bucket {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) >= max(l.sweepAt, maxTrackedBuckets) {
		l.sweep()
		// Sweep again only once the map has doubled, so that a map full of
		// live buckets is not scanned on every request.
		l.sweepAt = 2 * len(l.buckets)
	}

	return l.getOrCreate(l.keyOf(route))
}

// keyOf returns the bucket key of route: the shared bucket it was mapped to,
// or the route itself. l.mu must be held.
func (l *rateLimiter) keyOf(route string) string {
	if key, ok := l.routes[route]; ok {
		return key
	}
	return route
}

// current reports whether b is still the bucket route maps to.
func (l *rateLimiter) current(route string, b *bucket) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buckets[l.keyOf(route)] == b
}

func (l *rateLimiter) getOrCreate(key string) *bucket {
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{gate: make(chan struct{}, 1)}
		l.buckets[key] = b
	}
	return b
}

// sweep drops buckets whose limit has reset. A bucket in use, with a request
// in flight or waiting, is kept: dropping it would let a new bucket for the
// same route send alongside it.
func (l *rateLimiter) sweep() {
	now := time.Now()
	for key, b := range l.buckets {
		if b.reset.Before(now) && len(b.gate) == 0 {
			delete(l.buckets, key)
		}
	}
	for route, key := range l.routes {
		if _, ok := l.buckets[key]; !ok {
			delete(l.routes, route)
		}
	}
}

// acquire blocks until a request may be sent for route, counting it against
// the global limit if global. The caller must release the bucket.
func (l *rateLimiter) acquire(ctx context.Context, route string, global bool) (*bucket, error) {
	var b *bucket
	for {
		b = l.bucketFor(route)
		select {
		case b.gate <- struct{}{}:
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}

		// While this request waited, the route may have moved to a shared
		// bucket, or its bucket may have been swept. Queue on the bucket that
		// now holds its limits instead.
		if l.current(route, b) {
			break
		}
		<-b.gate
	}

	l.mu.Lock()
	wait := time.Until(l.globalUntil)
	if b.limited && b.remaining <= 0 {
		wait = max(wait, time.Until(b.reset))
	}
	l.mu.Unlock()

	if err := sleep(ctx, wait); err != nil {
		<-b.gate
		return nil, err
	}

	if global {
		if err := sleep(ctx, l.reserveGlobal()); err != nil {
			<-b.gate
			return nil, err
		}
	}

	return b, nil
}

// reserveGlobal takes a slot of the global limit and returns how long to wait
// for it. It allows a burst of a second's worth of requests, then spaces them
// evenly; a slot is taken even if the caller then gives up.
func (l *rateLimiter) reserveGlobal() time.Duration {
	interval := time.Duration(float64(time.Second) / l.globalRate)
	burst := time.Duration(l.globalRate) * interval

	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	next := l.globalNext
	if next.Before(now) {
		next = now
	}
	l.globalNext = next.Add(interval)

	return max(next.Sub(now)-(burst-interval), 0)
}

// release records the response headers (nil if the request failed) and frees the bucket.
func (l *rateLimiter) release(b *bucket, route, major string, h http.Header) {
	if h != nil {
		l.update(b, route, major, h)
	}
	<-b.gate
}

func (l *rateLimiter) update(b *bucket, route, major string, h http.Header) {
	remaining, errRemaining := strconv.Atoi(h.Get("X-RateLimit-Remaining"))
	resetAfter, errReset := strconv.ParseFloat(h.Get("X-RateLimit-Reset-After"), 64)

	l.mu.Lock()
	defer l.mu.Unlock()

	target := b
	if id := h.Get("X-RateLimit-Bucket"); id != "" {
		key := id + "|" + major
		target = l.getOrCreate(key)
		if previous, ok := l.routes[route]; !ok || previous != key {
			l.routes[route] = key
			delete(l.buckets, route)
		}
	}

	if errRemaining == nil && errReset == nil {
		target.limited = true
		target.remaining = remaining
		target.reset = time.Now().Add(seconds(resetAfter))
	}
}

func (l *rateLimiter) setGlobal(wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if until := time.Now().Add(wait); until.After(l.globalUntil) {
		l.globalUntil = until
	}
}

func seconds(s float64) time.Duration {
	return time.Duration(s * float64(time.Second))
}

// sleep waits for d, returning early with the context's cause if it is
// canceled.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return nil
	}

	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// routeKey groups a request path by rate limit route. Top-level resources stay
// literal because Discord limits per resource; other snowflakes are collapsed.
// major is that literal part, used to scope a shared bucket ID.
func routeKey(method, path string) (route, major string) {
	path, _, _ = strings.Cut(path, "?")
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")

	var kept []string
	for i, seg := range segments {
		switch {
		case i == 1 && (segments[0] == "channels" || segments[0] == "guilds"),
			(i == 1 || i == 2) && segments[0] == "webhooks":
			kept = append(kept, seg)
		case isSnowflake(seg):
			segments[i] = ":id"
		case isCode(segments, i):
			segments[i] = ":code"
		}
	}

	return method + " /" + strings.Join(segments, "/"), strings.Join(kept, "/")
}

// isCode reports whether segments[i] is an emoji, an invite or template code,
// or an ID that is not a snowflake: of a running Activity, or of a user in an
// app's own system. They share their route's limit, and left literal would add
// a route for each one.
func isCode(segments []string, i int) bool {
	if i == 0 {
		return false
	}
	switch segments[i-1] {
	case "reactions", "invites", "templates", "activity-instances", "identities":
		return true
	}
	// /applications/:id/application-identities/<provider type>/<user ID> and
	// /users/:id/application-identities/:id/<provider type>/<user ID>/delete
	return len(segments) > 2 && segments[2] == "application-identities" &&
		(segments[0] == "applications" && i == 4 || segments[0] == "users" && i == 5)
}

// routeTemplate is path with every ID, token and code replaced, unlike
// routeKey, which keeps the IDs that Discord limits per resource.
func routeTemplate(path string) string {
	segments := strings.Split(strings.TrimPrefix(redactPath(path), "/"), "/")
	for i, seg := range segments {
		switch {
		case isSnowflake(seg):
			segments[i] = ":id"
		case isCode(segments, i):
			segments[i] = ":code"
		}
	}
	return "/" + strings.Join(segments, "/")
}

func isSnowflake(s string) bool {
	if len(s) < 15 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// redactPath removes interaction and webhook tokens so paths are safe to log.
func redactPath(path string) string {
	path, _, _ = strings.Cut(path, "?")
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")

	if len(segments) >= 3 && (segments[0] == "webhooks" || segments[0] == "interactions") {
		segments[2] = ":token"
	}

	return "/" + strings.Join(segments, "/")
}
