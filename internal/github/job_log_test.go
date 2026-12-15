package github

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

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

			client := newTokenTestClient(t, server, "")

			contents, err := client.JobLog(t.Context(), "snapcrafters/audacity", "101288812850")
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
