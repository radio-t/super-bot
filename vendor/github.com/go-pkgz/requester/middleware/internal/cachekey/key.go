// Package cachekey prepares request fields for both cache middlewares.
package cachekey

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// ReadBody returns the body for the key and puts it back into the request. A body that is not included, nil or http.NoBody
// is not read and stays cacheable. For any other body, cacheable is false if the request is already canceled, if
// ContentLength is positive and differs from the number of bytes read, or if nothing was read and GetBody is set.
func ReadBody(req *http.Request, include bool) (body string, cacheable bool, err error) {
	if !include || req.Body == nil || req.Body == http.NoBody {
		return "", true, nil
	}
	select {
	case <-req.Context().Done(): // reading the body of a canceled request may block
		return "", false, nil
	default:
	}
	b, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return "", false, err //nolint:wrapcheck // each cache wraps the read error with its own message
	}
	req.Body = io.NopCloser(bytes.NewReader(b))

	// even with an unknown length, GetBody can restore a nonempty body on retry
	partial := req.ContentLength > 0 && int64(len(b)) != req.ContentLength
	if partial || (len(b) == 0 && req.GetBody != nil) {
		return "", false, nil
	}
	return string(b), true, nil
}

// Headers encodes selected headers in a stable order. A nil filter keeps all headers.
func Headers(header http.Header, keep func(string) bool) string {
	headers := make([]string, 0, len(header))
	for name, vals := range header {
		if keep != nil && !keep(name) {
			continue
		}
		var hb strings.Builder
		fmt.Fprintf(&hb, "%d:%s", len(name), name)
		for _, v := range vals {
			fmt.Fprintf(&hb, "%d:%s", len(v), v)
		}
		// the whole record is length-prefixed too, a multi-valued header can't look like several headers
		headers = append(headers, fmt.Sprintf("%d:%s", hb.Len(), hb.String()))
	}
	sort.Strings(headers)
	return strings.Join(headers, "")
}

// Host returns the host of the request, which overrides the one of the URL.
func Host(req *http.Request) string {
	if req.Host != "" {
		return req.Host
	}
	return req.URL.Host
}

// URL separates the opaque part because URL.String omits the user and host when it is set.
func URL(u *url.URL) (plain, opaque string) {
	copyURL := *u
	copyURL.Opaque = ""
	return copyURL.String(), u.Opaque
}
