package middleware

import (
	"context"
	"net/http"
)

// MaxConcurrent middleware limits the total concurrency for a given requester. A request above the limit waits until
// another one gets its response or fails, or until its own context is canceled.
func MaxConcurrent(maxLimit int) func(http.RoundTripper) http.RoundTripper {
	sema := make(chan struct{}, maxLimit)
	return func(next http.RoundTripper) http.RoundTripper {
		fn := func(req *http.Request) (*http.Response, error) {
			select {
			case sema <- struct{}{}:
			case <-req.Context().Done():
				if req.Body != nil {
					_ = req.Body.Close() // a round tripper must close the body even if the request is not sent
				}
				err := context.Cause(req.Context())
				if err == nil { // possible before Go 1.25 if the context is not from the standard library
					err = req.Context().Err()
				}
				return nil, err //nolint:wrapcheck // url.Error looks for a timeout in this error, not in a wrapped one
			}
			defer func() {
				<-sema
			}()
			return next.RoundTrip(req)
		}
		return RoundTripperFunc(fn)
	}
}
