package scan

import (
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
)

// RequestUsage counts authenticated requests made by one monitor worker. The
// counter excludes redirects to artifact hosts and is independent of concurrent
// jobs sharing the repository's GitHub rate limit.
type RequestUsage struct {
	// ResponseBytes optionally caps all GitHub response bodies, including
	// unauthenticated redirects to job log storage.
	ResponseBytes int64
	requests      atomic.Int64
}

// RoundTrip records an authenticated GitHub API request and sends it.
func (s *RequestUsage) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Hostname() == "api.github.com" && request.Header.Get("Authorization") != "" {
		s.requests.Add(1)
	}

	response, err := http.DefaultTransport.RoundTrip(request)
	if err == nil && s.ResponseBytes > 0 {
		response.Body = http.MaxBytesReader(nil, response.Body, s.ResponseBytes)
	}

	return response, err
}

// Report writes the count as a best-effort diagnostic.
func (s *RequestUsage) Report(output io.Writer) {
	// This diagnostic has no effect on the monitor result.
	_, _ = fmt.Fprintf(output, "GitHub REST requests sent by monitor worker: %d\n", s.requests.Load())
}
