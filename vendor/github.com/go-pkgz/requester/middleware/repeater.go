package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
)

// RepeaterSvc defines repeater interface
type RepeaterSvc interface {
	Do(ctx context.Context, fun func() error, errs ...error) (err error)
}

// Repeater sets middleware with provided RepeaterSvc to retry failed requests
func Repeater(repeater RepeaterSvc, failOnCodes ...int) RoundTripperHandler {

	return func(next http.RoundTripper) http.RoundTripper {

		fn := func(req *http.Request) (*http.Response, error) {
			if repeater == nil {
				return next.RoundTrip(req)
			}

			hasBody := req.Body != nil && req.Body != http.NoBody
			sent := false
			var resp *http.Response
			var err error
			// http.Client ignores a response returned with an error, so the last failed one is closed too
			fail := func(e error) error {
				if resp != nil && resp.Body != nil {
					_ = resp.Body.Close()
				}
				return e
			}
			attempt := func() error {
				if sent && hasBody {
					body, bodyErr := req.GetBody()
					if bodyErr != nil {
						return fmt.Errorf("failed to get request body: %w", bodyErr)
					}
					req.Body = body
				}
				sent = true
				resp, err = next.RoundTrip(req)
				if err != nil {
					return fail(err)
				}
				// no explicit codes provided, fail on any 4xx or 5xx
				if len(failOnCodes) == 0 && resp.StatusCode >= 400 {
					return fail(errors.New(resp.Status))
				}
				// fail on provided codes only
				if slices.Contains(failOnCodes, resp.StatusCode) {
					return fail(errors.New(resp.Status))
				}
				return nil
			}

			var e error
			if hasBody && req.GetBody == nil {
				e = attempt() // the body can't be read again, another attempt would send an empty one
			} else {
				e = repeater.Do(req.Context(), attempt)
			}
			if !sent && hasBody {
				_ = req.Body.Close() // a round tripper must close the body even if the request is not sent
			}
			if e != nil {
				return resp, fmt.Errorf("repeater: %w", e)
			}
			return resp, nil
		}
		return RoundTripperFunc(fn)
	}
}
