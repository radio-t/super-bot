package middleware

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-pkgz/requester/middleware/internal/cachekey"
)

// CacheEntry represents a cached response with metadata
type CacheEntry struct {
	resp      *http.Response // without the body and the request
	body      []byte
	createdAt time.Time
}

// newCacheEntry keeps a copy of the response with the body, which is already read
func newCacheEntry(resp *http.Response, body []byte) CacheEntry {
	stored := copyResponse(resp)
	stored.Body, stored.Request = nil, nil
	return CacheEntry{resp: stored, body: body}
}

// response makes a response to the request from the stored one
func (e CacheEntry) response(req *http.Request) *http.Response {
	resp := copyResponse(e.resp)
	resp.Body, resp.Request = io.NopCloser(bytes.NewReader(e.body)), req
	if req.Method != http.MethodHead { // a HEAD response has the length without the body
		resp.ContentLength = int64(len(e.body))
	}
	return resp
}

// copyResponse makes a copy, so a change of one response is not seen in another one
func copyResponse(resp *http.Response) *http.Response {
	res := *resp
	res.Header, res.Trailer = resp.Header.Clone(), resp.Trailer.Clone()
	res.TransferEncoding = slices.Clone(resp.TransferEncoding)
	if resp.TLS != nil {
		state := *resp.TLS
		res.TLS = &state
	}
	return &res
}

// CacheMiddleware implements in-memory cache for HTTP responses with TTL-based eviction
type CacheMiddleware struct {
	next           http.RoundTripper
	ttl            time.Duration
	maxKeys        int
	includeBody    bool
	headers        []string
	allowedCodes   []int
	allowedMethods []string

	local  *cacheStore // responses this chain got
	shared *cacheStore // responses for all chains of the handler, Requester.Do makes a new chain for each call
}

// cacheKey identifies a response, transport is nil in the store of a single chain
type cacheKey struct {
	transport *http.Transport
	hash      string
}

// cacheStore keeps up to the maximum number of entries. Expired entries are never returned, but can stay in memory
// until the next get
type cacheStore struct {
	entries map[cacheKey]CacheEntry
	keys    []cacheKey // maintains insertion order
	mu      sync.Mutex
}

func newCacheStore() *cacheStore { return &cacheStore{entries: make(map[cacheKey]CacheEntry)} }

// get removes the expired entries and returns the one of the key
func (s *cacheStore) get(key cacheKey, ttl time.Duration) (entry CacheEntry, found bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.keys) > 0 && time.Since(s.entries[s.keys[0]].createdAt) >= ttl {
		s.removeOldest()
	}
	entry, found = s.entries[key]
	return entry, found
}

// put stores the entry as the newest one and removes the oldest ones above maxKeys
func (s *cacheStore) put(key cacheKey, entry CacheEntry, maxKeys int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, found := s.entries[key]; found { // stored by a request that ran at the same time
		s.keys = slices.DeleteFunc(s.keys, func(k cacheKey) bool { return k == key })
	}
	entry.createdAt = time.Now() // under the lock, so the keys are in the order of time
	s.entries[key] = entry
	s.keys = append(s.keys, key)
	for len(s.keys) > max(maxKeys, 0) {
		s.removeOldest()
	}
}

func (s *cacheStore) removeOldest() {
	delete(s.entries, s.keys[0])
	s.keys = s.keys[1:]
}

// RoundTrip implements http.RoundTripper
func (c *CacheMiddleware) RoundTrip(req *http.Request) (*http.Response, error) {
	if !slices.Contains(c.allowedMethods, req.Method) {
		return c.send(req)
	}

	bodyKey, cacheable, err := cachekey.ReadBody(req, c.includeBody)
	if err != nil {
		return nil, fmt.Errorf("cache: failed to read request body: %w", err)
	}
	if !cacheable {
		return c.send(req)
	}

	var selectedHeaders string
	if len(c.headers) > 0 {
		selectedHeaders = cachekey.Headers(req.Header, c.headerAllowed)
	}
	key := cacheKey{hash: hashRequest(req, bodyKey, selectedHeaders)}
	entry, found := c.local.get(key, c.ttl)

	// a middleware below the cache could add credentials. Share only over a direct transport,
	// with all headers and either no body or a nonempty body in the key.
	transport, direct := c.next.(*http.Transport)
	shareable := direct && (req.Body == nil || req.Body == http.NoBody || bodyKey != "")
	var sharedKey cacheKey
	if !found && shareable {
		allHeaders := cachekey.Headers(req.Header, nil)
		sharedKey = cacheKey{transport: transport, hash: hashRequest(req, key.hash, allHeaders)}
		entry, found = c.shared.get(sharedKey, c.ttl)
	}

	if found {
		if req.Body != nil {
			_ = req.Body.Close() // the transport does it for a request it sends
		}
		return entry.response(req), nil
	}

	// fetch fresh response
	resp, err := c.send(req)
	if err != nil {
		return resp, err
	}

	// a nil body is left to http.Client, which rejects one with a positive length except for HEAD
	if !slices.Contains(c.allowedCodes, resp.StatusCode) || resp.Body == nil {
		return resp, nil
	}

	// read and store response body
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return resp, fmt.Errorf("cache: failed to read response body: %w", err)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))

	entry = newCacheEntry(resp, body)
	c.local.put(key, entry, c.maxKeys)
	if shareable && !forOneClient(resp.Header) {
		c.shared.put(sharedKey, entry, c.maxKeys)
	}
	return resp, nil
}

// send passes the request on without the cache
func (c *CacheMiddleware) send(req *http.Request) (*http.Response, error) {
	resp, err := c.next.RoundTrip(req)
	if err != nil {
		return resp, fmt.Errorf("cache: transport error: %w", err)
	}
	return resp, nil
}

// forOneClient is true if the response sets a cookie or its Cache-Control has no-store or private
func forOneClient(header http.Header) bool {
	if len(header.Values("Set-Cookie")) > 0 {
		return true
	}
	for _, directive := range strings.Split(strings.Join(header.Values("Cache-Control"), ","), ",") {
		name, _, _ := strings.Cut(directive, "=") // private can have a list of headers
		name = strings.TrimSpace(name)
		if strings.EqualFold(name, "no-store") || strings.EqualFold(name, "private") {
			return true
		}
	}
	return false
}

func (c *CacheMiddleware) headerAllowed(name string) bool {
	// a name set directly in the map can be in any case
	return slices.ContainsFunc(c.headers, func(h string) bool { return strings.EqualFold(h, name) })
}

// hashRequest length-prefixes each field so a value can't be read as part of another field.
func hashRequest(req *http.Request, extra, headers string) string {
	plain, opaque := cachekey.URL(req.URL)
	var sb strings.Builder
	for _, part := range []string{req.Method, plain, opaque, cachekey.Host(req), extra, headers} {
		fmt.Fprintf(&sb, "%d:%s", len(part), part)
	}

	hash := sha256.Sum256([]byte(sb.String()))
	return fmt.Sprintf("%x", hash)
}

// Cache creates caching middleware with provided options. Every client the middleware is used in keeps the responses
// it receives. Requester.Do makes a new client for each call, so a response is also kept for the other clients if Cache is
// the first middleware and sends over an *http.Transport. They get it for a request that is the same in every header and
// goes over the same transport, unless the response sets a cookie or has no-store or private in its Cache-Control.
// A request with a body needs CacheWithBody for that. The cache doesn't see which proxy the transport picks for a request, so use a
// separate Cache for each route if the response depends on it.
func Cache(opts ...CacheOption) RoundTripperHandler {
	shared := newCacheStore()
	return func(next http.RoundTripper) http.RoundTripper {
		c := &CacheMiddleware{
			next:           next,
			ttl:            5 * time.Minute,
			maxKeys:        1000,
			allowedCodes:   []int{200},
			allowedMethods: []string{http.MethodGet},
			local:          newCacheStore(),
			shared:         shared,
		}

		for _, opt := range opts {
			opt(c)
		}

		return c
	}
}

// CacheOption represents cache middleware options
type CacheOption func(c *CacheMiddleware)

// CacheTTL sets cache TTL
func CacheTTL(ttl time.Duration) CacheOption {
	return func(c *CacheMiddleware) {
		c.ttl = ttl
	}
}

// CacheSize sets maximum number of cached entries, separately for the cache of each client and the one shared by all clients
func CacheSize(size int) CacheOption {
	return func(c *CacheMiddleware) {
		c.maxKeys = size
	}
}

// CacheWithBody includes request body in cache key. A request with a body, other than http.NoBody, bypasses the cache if
// its ContentLength is positive and differs from the number of bytes read, or if nothing was read and GetBody is set
func CacheWithBody(c *CacheMiddleware) {
	c.includeBody = true
}

// CacheWithHeaders includes specified headers in cache key
func CacheWithHeaders(headers ...string) CacheOption {
	return func(c *CacheMiddleware) {
		c.headers = headers
	}
}

// CacheStatuses sets which response status codes should be cached
func CacheStatuses(codes ...int) CacheOption {
	return func(c *CacheMiddleware) {
		c.allowedCodes = codes
	}
}

// CacheMethods sets which HTTP methods should be cached
func CacheMethods(methods ...string) CacheOption {
	return func(c *CacheMiddleware) {
		c.allowedMethods = methods
	}
}
