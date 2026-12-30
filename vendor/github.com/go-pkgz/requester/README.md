# Requester

[![Build Status](https://github.com/go-pkgz/requester/workflows/build/badge.svg)](https://github.com/go-pkgz/requester/actions) [![Coverage Status](https://coveralls.io/repos/github/go-pkgz/requester/badge.svg?branch=master)](https://coveralls.io/github/go-pkgz/requester?branch=master) [![Go Reference](https://pkg.go.dev/badge/github.com/go-pkgz/requester.svg)](https://pkg.go.dev/github.com/go-pkgz/requester)


The package provides a very thin wrapper (no external dependencies) for `http.Client`, allowing the use of layers (middlewares) at the `http.RoundTripper` level. The goal is to maintain the way users leverage the stdlib HTTP client while adding a few useful extras on top of the standard `http.Client`.

_Please note: this is not a replacement for `http.Client`, but rather a companion library._

```go
    rq := requester.New(                        // make the requester
        http.Client{Timeout: 5*time.Second},    // set http client
        middleware.MaxConcurrent(8),            // maximum number of concurrent requests
        middleware.JSON,                        // set json headers
        middleware.SecretHeader("X-AUTH", "123456789"), // set some auth header, kept on the original host and its subdomains
        logger.New(logger.Std).Middleware,      // enable logging with the standard logger
    )
    
    req, err := http.NewRequest("GET", "http://example.com/api", nil) // create the usual http.Request
    req.Header.Set("foo", "bar") // do the usual things with request, for example set some custome headers
    resp, err := rq.Do(req) // instead of client.Do call requester.Do
```


## Install and update

`go get -u github.com/go-pkgz/requester`

## Overview

*Built-in middlewares:*

- `Header` - sets a user-defined header on all requests. 
- `SecretHeader` - sets a user-defined header carrying a credential, kept on the original host and its subdomains
- `MaxConcurrent` - sets maximum concurrency
- `Retry` - sets retry on errors and status codes
- `Cache` - keeps responses in memory
- `JSON` - sets headers `"Content-Type": "application/json"` and `"Accept": "application/json"`
- `BasicAuth(user, passwd string)` - adds HTTP Basic Authentication, kept on the original host and its subdomains

*Interfaces for external middlewares:*

- `Repeater` - sets repeater to retry failed requests. Doesn't provide repeater implementation but wraps it. Compatible with any repeater (for example [go-pkgz/repeater](https://github.com/go-pkgz/repeater)) implementing a single method interface `Do(ctx context.Context, fun func() error, errors ...error) (err error)` interface. 
- `Cache` - sets any `cache.Service` implementation to be used for request/response caching. Doesn't provide cache, but wraps it. Compatible with any cache (for example a family of caches from [go-pkgz/lcw](https://github.com/go-pkgz/lcw)) implementing a single-method interface `Get(key string, fn func() (interface{}, error)) (val interface{}, err error)`
- `Logger` - sets logger, compatible with any implementation  of a single-method interface `Logf(format string, args ...interface{})`, for example [go-pkgz/lgr](https://github.com/go-pkgz/lgr)
- `CircuitBreaker` - sets circuit breaker, interface compatible with [sony/gobreaker](https://github.com/sony/gobreaker)

Users can add any custom middleware. All it needs is a handler `RoundTripperHandler func(http.RoundTripper) http.RoundTripper`. 
Convenient functional adapter `middleware.RoundTripperFunc` provided.
 
See examples of the usage in [_example](https://github.com/go-pkgz/requester/tree/master/_example)

### Header middleware

`Header` middleware adds a user-defined header to all requests. It expects the name and the value of the header. For example:

```go
rq := requester.New(http.Client{}, middleware.Header("X-Trace", "6f1a2b"))
```

Headers carrying credentials, i.e. `Authorization`, `Www-Authenticate`, `Cookie`, `Cookie2`, `Proxy-Authorization` and `Proxy-Authenticate`, are not set once a followed redirect leaves the host the request started from, the same way `http.Client` treats them. Any other header is set on every hop. Hosts are compared as they are written, so the unicode and the punycode form of an internationalised host count as two hosts and the credential stays behind.

### SecretHeader middleware

`SecretHeader` adds a header the same way `Header` does, but treats it as a credential regardless of its name. The header is set while the redirect chain stays on the host the request started from, or on one of its subdomains, and removed once the chain leaves it. Since `http.Client` copies a header it doesn't recognise as a credential to every hop, the removal covers the whole header, so a value the caller set on the request, or one a `CheckRedirect` hook set for the destination, goes with it. Use it for custom headers carrying a secret:

```go
rq := requester.New(http.Client{}, middleware.SecretHeader("X-Auth", "123456789"))
```
### MaxConcurrent middleware

`MaxConcurrent` middleware can be used to limit the concurrency of a given requester and limit overall concurrency for multiple requesters. A request above the limit waits until another one gets its response or fails, or until its own context is canceled, which includes the timeout of the client. Reading the body of a response is not limited, unless a middleware listed before `MaxConcurrent` reads it, as `Cache` does. For the first case, `MaxConcurrent(N)` should be created in the requester chain of middlewares. For example, `rq := requester.New(http.Client{Timeout: 3 * time.Second}, middleware.MaxConcurrent(8))`. To make it global, `MaxConcurrent` should be created once, outside the chain, and passed into each requester. For example:

```go
mc := middleware.MaxConcurrent(16)
rq1 := requester.New(http.Client{Timeout: 3 * time.Second}, mc)
rq2 := requester.New(http.Client{Timeout: 1 * time.Second}, middleware.JSON, mc)
```
### Retry middleware

Retry middleware provides a flexible retry mechanism with different backoff strategies. By default, it retries on network errors and 5xx responses.

```go
// up to 3 attempts with exponential backoff, starting from 100ms
rq := requester.New(http.Client{}, middleware.Retry(3, 100*time.Millisecond))

// retry with custom options
rq := requester.New(http.Client{}, middleware.Retry(3, 100*time.Millisecond,
    middleware.RetryWithBackoff(middleware.BackoffLinear),    // use linear backoff
    middleware.RetryMaxDelay(5*time.Second),                  // cap maximum delay
    middleware.RetryWithJitter(0.1),                          // add 10% randomization
    middleware.RetryOnCodes(503, 502),                        // retry only on specific codes
    // or middleware.RetryExcludeCodes(404, 401),             // alternatively, retry on all 4xx and 5xx except these codes
    middleware.RetryBufferBodies(true),                       // enable body buffering for retries
    middleware.RetryMaxBufferSize(50*1024*1024),             // set max buffer size to 50MB
))
```

Default configuration:
- Max delay: 30s
- Exponential backoff
- 10% jitter
- Retries on 5xx status codes
- Body buffering: disabled (preserves streaming behavior)

#### Request Body Handling

For requests with bodies (POST, PUT, PATCH), the retry middleware handles body replay as follows:

- If `req.GetBody` is set (automatic for `strings.Reader`, `bytes.Buffer`, `bytes.Reader`), it uses that for retries
- If `req.GetBody` is nil and body buffering is disabled (default), requests won't be retried to preserve streaming
- If body buffering is enabled with `RetryBufferBodies(true)`:
  - Bodies up to `maxBufferSize` are buffered and can be retried
  - Bodies exceeding `maxBufferSize` fail immediately with an error
- Use `RetryMaxBufferSize(size)` to adjust the buffer limit (default: 10MB when enabled)

This default behavior ensures large file uploads work without memory issues, while you can opt-in to buffering for API requests that need retries.

Retry Options:
- `RetryWithBackoff(t BackoffType)` - set backoff strategy (Constant, Linear, or Exponential)
- `RetryMaxDelay(d time.Duration)` - cap the delay between retries before jitter, which can shorten or extend it
- `RetryWithJitter(f float64)` - add randomization to delays (0-1.0 factor)
- `RetryOnCodes(codes ...int)` - retry only on specific status codes
- `RetryExcludeCodes(codes ...int)` - retry on all 4xx and 5xx codes except specified
- `RetryBufferBodies(enabled bool)` - enable or disable automatic body buffering for retries
- `RetryMaxBufferSize(size int64)` - set maximum size of request bodies that will be buffered

Note: `RetryOnCodes` and `RetryExcludeCodes` are mutually exclusive and can't be used together.

### Cache middleware

Cache middleware provides an **in-memory caching layer** for HTTP responses. It improves performance by avoiding repeated network calls for the same request.

#### **Basic Usage**

```go
rq := requester.New(http.Client{}, middleware.Cache())
```

By default:

- Only GET requests are cached
- TTL (Time-To-Live) is 5 minutes
- Maximum cache size is 1000 entries
- Caches only HTTP 200 responses


#### **Cache Configuration Options**

```go
rq := requester.New(http.Client{}, middleware.Cache(
    middleware.CacheTTL(10*time.Minute),        // change TTL to 10 minutes
    middleware.CacheSize(500),                  // limit cache to 500 entries
    middleware.CacheMethods(http.MethodGet, http.MethodPost), // allow caching for GET and POST
    middleware.CacheStatuses(200, 201, 204),    // cache only responses with these status codes
    middleware.CacheWithBody,                   // include request body in cache key
    middleware.CacheWithHeaders("Authorization", "X-Custom-Header"), // include selected headers in cache key
))
```

#### Cache Key Composition

By default, the cache key is generated using:

- HTTP **method**
- Full **URL**
- Effective **host**, i.e. `Request.Host` when set, falling back to the host of the URL
- (Optional) **Headers** (if `CacheWithHeaders` is enabled)
- (Optional) **Body** (if `CacheWithBody` is enabled)

For example, enabling `CacheWithHeaders("Authorization")` will cache the same URL differently **for each unique Authorization token**. The key includes only headers set before the request reaches the cache, so list `Cache` before `BasicAuth`, `Header` and other middlewares adding headers.

With `CacheWithBody`, a request with a body, other than `http.NoBody`, bypasses the cache if its `ContentLength` is positive and differs from the number of bytes read, or if nothing was read and `GetBody` is set. This can happen when the same request is sent again and its body was already read. Otherwise, if the length is unknown, the cache takes what is left of the body as the whole body.

#### Cache and `Do`

A client made with `Client()` keeps the responses it receives from the server and looks them up by the key above. `Do` makes a new client for every call, so the `Cache` handler also keeps responses for all clients. A client without a response of its own uses one of these only if:

- `Cache` is the first middleware of the requester and sends directly over an `*http.Transport`, like the one a plain `http.Client{}` uses. A middleware or another transport below the cache could add credentials, and the cache would not see them
- the request has the same headers, all of them, whatever `CacheWithHeaders` selects
- the response has no `Set-Cookie` header, and neither `no-store` nor `private` in its `Cache-Control`
- the request has no body, or `CacheWithBody` is enabled and the bodies are the same

Requesters with the same `Cache` handler share these responses if they have the same transport. The cache doesn't see which proxy the transport picks for a request, for example if `Transport.Proxy` reads the request context. Use a separate `Cache()` for each route if the response depends on it.

`CacheSize` applies separately to the cache of each client and to the one shared by all clients. The shared one keeps up to `CacheSize` whole responses in memory between calls to `Do`, even if none of them is ever used again. An expired response can stay in memory until the next lookup in that cache.

If a header differs in every request, like a request ID, `Do` never finds a response in the cache. Keep a client made with `Client()` in this case, and select every header the response depends on, such as `Authorization`, with `CacheWithHeaders`.

#### Cache Eviction Strategy

- **Entries expire** when the TTL is reached.
- **If the cache reaches its maximum size**, the **oldest entry is evicted** (FIFO order).


#### Cache Limitations

- **Only caches complete HTTP responses.** Streaming responses are **not** supported.
- **Does not cache responses with status codes other than 200** (unless explicitly allowed).
- **Uses in-memory storage**, meaning the cache **resets on application restart**.


### JSON middleware

`JSON` middleware sets headers `"Content-Type": "application/json"` and `"Accept": "application/json"`.

```go
rq := requester.New(http.Client{}, middleware.JSON)
```
    
### BasicAuth middleware

`BasicAuth` middleware adds HTTP Basic Authentication to all requests. It expects a username and password. For example:

```go
rq := requester.New(http.Client{}, middleware.BasicAuth("user", "passwd"))
```

Credentials are set while the redirect chain stays on the host the request started from, or on one of its subdomains, and left out once the chain leaves it. A credential the client itself puts in for the destination, through a `CheckRedirect` hook or a cookie jar, is not touched.

----

### Logging middleware interface

Logger should implement `logger.Service` interface with a single method `Logf(format string, args ...interface{})`. 
For convenience, func type `logger.Func` is provided as an adapter to allow the use of ordinary functions as `logger.Service`. 

One basic implementation is included: `logger.Std`, a wrapper for stdlib logger. With a nil logger nothing is logged.

logging options:

- `Prefix(prefix string)` sets prefix for each logged line
- `WithBody` - allows request's body logging
- `WithHeaders` - allows request's headers logging

Note: If logging is allowed, it will log the URL, method, and may log headers and the request body. It may affect application security. For example, if a request passes some sensitive information as part of the body or header. In this case, consider turning logging off or providing your own logger to suppress all that you need to hide.


### Cache middleware interface

Cache expects the `cache.Service` interface with a single method: `Get(key string, fn func() (interface{}, error)) (val interface{}, err error)`. [LCW](https://github.com/go-pkgz/lcw/) can be used directly, and in order to adopt other caches, see the provided `cache.ServiceFunc`.

#### Caching Key and Allowed Requests

By default, only `GET` calls are cached. This can be changed with the `Methods(methods ...string)` option. The default key is composed of the full URL, the effective host (`Request.Host` when set, otherwise the host of the URL) and the method. Requests that differ only in a header, such as `Authorization`, share a cached response unless one of the options below adds this header to the key. The key includes only headers set before the request reaches the cache, so list the cache middleware before `BasicAuth`, `Header` and other middlewares adding headers.

Several options define what part of the request will be used for the key:

-  `KeyWithHeaders` - adds all headers to a key
-  `KeyWithHeadersIncluded(headers ...string)` - adds only requested headers
-  `KeyWithHeadersExcluded(headers ...string)` - adds all headers except the listed ones
-  `KeyWithBody` - reads the entire request body into memory before sending the request and includes it in the cache key, not suitable for endless streams. A request with a body, other than `http.NoBody`, bypasses the cache if its `ContentLength` is positive and differs from the number of bytes read, or if nothing was read and `GetBody` is set. This can happen when the same request is sent again
-  `KeyFunc` - any custom logic provided by the caller, replaces the default key

example: `cache.New(lruCache, cache.Methods("GET", "POST"), cache.KeyFunc(func(r *http.Request) string { return r.Method + r.URL.String() }))`

#### cache and streaming response

`Cache` is **not compatible** with HTTP streaming mode. Practically, this is rare and exotic, but allowing `Cache` will effectively transform the streaming response into a "get it all" typical response. This is due to the fact that the cache has to read the response body fully to save it, so technically streaming will be working, but the client will receive all the data at once.

### Repeater middleware interface

`Repeater` expects a single method interface `Do(ctx context.Context, fun func() error, errs ...error) (err error)`. [repeater](https://github.com/go-pkgz/repeater) can be used directly by a client that sends one request at a time. In v2, a `Repeater` is not safe for concurrent use. For concurrent requests, pass a wrapper whose `Do` method creates a new `Repeater` for each call.

By default, the repeater will retry on any error and any status code >= 400. However, the user can pass `failOnCodes` to explicitly define which status codes, besides transport errors, should be retried. For example: `Repeater(repeaterSvc, 500, 400)` repeats requests on transport errors and on 500 and 400 statuses only.

In a special case where the user wants to retry only on the underlying transport errors (network, timeouts, etc.) and not on any status codes `Repeater(repeaterSvc, 0)` can be used.

A request with a body is repeated only if `req.GetBody` is set (automatic for `strings.Reader`, `bytes.Buffer`, `bytes.Reader`). Other bodies can't be read again, so such a request is sent once.

### User-Defined Middlewares

Users can add any additional handlers (middleware) to the chain. Each middleware provides `middleware.RoundTripperHandler` and
can alter the request or implement any other custom functionality.

Example of a handler resetting a particular header:

```go
maskHeader := func(next http.RoundTripper) http.RoundTripper {
    fn := func(req *http.Request) (*http.Response, error) {
        req.Header.Del("deleteme")
        return next.RoundTrip(req)
    }
    return middleware.RoundTripperFunc(fn)
}

rq := requester.New(http.Client{}, maskHeader)
```

## Adding middleware to requester
There are 3 ways to add middleware(s):

-  Pass it to the `New` constructor, i.e. `requester.New(http.Client{}, middleware.MaxConcurrent(8), middleware.Header("foo", "bar"))`
-  Add after construction with the `Use` method
-  Create a new, inherited requester by using `With`:

```go
rq := requester.New(http.Client{}, middleware.Header("foo", "bar")) // make requester enforcing header foo:bar
resp, err := rq.Do(some_http_req) // send a request

rqLimited := rq.With(middleware.MaxConcurrent(8)) // make requester from rq (foo:bar enforced) and add 8 max concurrency
resp, err = rqLimited.Do(some_http_req)
```

## Getting http.Client with all middlewares

For convenience, `requester.Client()` returns `*http.Client` with all middlewares injected. From this point, the user can call `Do` on this client, and it will invoke the request with all the middlewares.

## Helpers and adapters

- `CircuitBreakerFunc func(req func() (interface{}, error)) (interface{}, error)` - adapter to allow the use of an ordinary functions as CircuitBreakerSvc.
- `logger.Func func(format string, args ...interface{})` - functional adapter for `logger.Service`.
- `cache.ServiceFunc func(key string, fn func() (interface{}, error)) (interface{}, error)` - functional adapter for `cache.Service`.
- `RoundTripperFunc func(*http.Request) (*http.Response, error)` - functional adapter for `http.RoundTripper`
