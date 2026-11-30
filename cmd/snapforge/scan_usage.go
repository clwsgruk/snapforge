package main

import (
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
)

// scanUsage counts authenticated requests made by one monitor worker. The
// counter excludes redirects to artifact hosts and is independent of concurrent
// jobs sharing the repository's GitHub rate limit.
type scanUsage struct {
	requests atomic.Int64
}

func (s *scanUsage) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Hostname() == "api.github.com" && request.Header.Get("Authorization") != "" {
		s.requests.Add(1)
	}

	return http.DefaultTransport.RoundTrip(request)
}

func (s *scanUsage) report(output io.Writer) {
	// This diagnostic has no effect on the monitor result.
	_, _ = fmt.Fprintf(output, "GitHub REST requests sent by monitor worker: %d\n", s.requests.Load())
}
