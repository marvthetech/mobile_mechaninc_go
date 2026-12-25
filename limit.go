package main

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Each client may send a short burst, then one request per refill interval.
// The site-wide limit caps a flood spread across many addresses.
const (
	clientBurst  = 5
	clientRefill = 2 * time.Minute
	siteBurst    = 60
	siteRefill   = 30 * time.Second
)

// bucket is a token bucket. Tokens refill continuously up to the burst size.
type bucket struct {
	tokens float64
	last   time.Time
}

func (b *bucket) refill(now time.Time, burst int, every time.Duration) {
	b.tokens = min(float64(burst), b.tokens+float64(now.Sub(b.last))/float64(every))
	b.last = now
}

// limiter holds its state in memory: it resets on restart and is per process.
type limiter struct {
	mu         sync.Mutex
	clients    map[string]*bucket
	site       bucket
	lastSweep  time.Time
	trustProxy bool
	now        func() time.Time
}

func newLimiter(trustProxy bool) *limiter {
	now := time.Now()
	return &limiter{
		clients: make(map[string]*bucket), site: bucket{siteBurst, now},
		lastSweep: now, trustProxy: trustProxy, now: time.Now,
	}
}

func (l *limiter) allow(r *http.Request) bool {
	key := clientKey(r, l.trustProxy)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()

	// Drop clients whose buckets have fully refilled, so memory stays bounded.
	if full := clientBurst * clientRefill; now.Sub(l.lastSweep) > full {
		for k, b := range l.clients {
			if now.Sub(b.last) > full {
				delete(l.clients, k)
			}
		}
		l.lastSweep = now
	}

	l.site.refill(now, siteBurst, siteRefill)
	client := l.clients[key]
	if client != nil {
		client.refill(now, clientBurst, clientRefill)
	}
	// Check both limits before spending, so a blocked client cannot use up
	// the site-wide allowance.
	if l.site.tokens < 1 || (client != nil && client.tokens < 1) {
		return false
	}
	if client == nil {
		client = &bucket{clientBurst, now}
		l.clients[key] = client
	}
	client.tokens--
	l.site.tokens--
	return true
}

// clientKey identifies the sender. Behind a trusted proxy it uses the last
// X-Forwarded-For entry, the only one added by the proxy itself; earlier
// entries are supplied by the client and can be forged.
func clientKey(r *http.Request, trustProxy bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if trustProxy {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			last := values[len(values)-1]
			last = strings.TrimSpace(last[strings.LastIndex(last, ",")+1:])
			if _, err := netip.ParseAddr(last); err == nil {
				host = last
			}
		}
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap()
	if addr.Is6() {
		// One IPv6 customer usually controls a whole /64.
		prefix, _ := addr.WithZone("").Prefix(64)
		return prefix.String()
	}
	return addr.String()
}
