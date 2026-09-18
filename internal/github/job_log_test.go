package github

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
)

type logTransport func(*http.Request) (*http.Response, error)

func (f logTransport) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestJobLogFollowsDownloadRedirect(t *testing.T) {
	diagnostic := "snapcraft internal error: ServerError()\n"

	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "available", true: "unavailable"}[missing], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch request.URL.Path {
				case "/repos/snapcrafters/audacity/actions/jobs/101288812850/logs":
					if missing {
						http.Error(writer, "expired", http.StatusNotFound)

						return
					}

					http.Redirect(writer, request, "/download", http.StatusFound)
				case "/download":
					_, writeStringErr := io.WriteString(writer, diagnostic)
					if writeStringErr != nil {
						t.Errorf("write log: %v", writeStringErr)
					}
				default:
					t.Errorf("unexpected log request: %s", request.URL.Path)
					http.NotFound(writer, request)
				}
			}))
			defer server.Close()

			endpoint, err := url.Parse(server.URL)
			if err != nil {
				t.Fatalf("parse test endpoint: %v", err)
			}

			rest, err := api.NewRESTClient(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: logTransport(func(request *http.Request) (*http.Response, error) {
				local := request.Clone(request.Context())
				local.URL.Scheme, local.URL.Host = endpoint.Scheme, endpoint.Host

				return http.DefaultTransport.RoundTrip(local)
			})})
			if err != nil {
				t.Fatalf("create REST client: %v", err)
			}

			contents, err := (&Client{rest: rest}).JobLog(t.Context(), "snapcrafters/audacity", "101288812850")
			if missing {
				if err == nil || contents != "" {
					t.Fatalf("missing log=%q, error=%v", contents, err)
				}
			} else if err != nil || contents != diagnostic {
				t.Fatalf("job log=%q, error=%v", contents, err)
			}
		})
	}
}
