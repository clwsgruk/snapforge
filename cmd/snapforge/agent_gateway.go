package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

const (
	openRouterHost       = "openrouter.ai"
	maxProviderBodyBytes = 16 << 20
)

var errInvalidProviderCredential = errors.New("OpenRouter credential must contain one nonempty token")

func newAgentGatewayCommand() *cobra.Command {
	return newGatewayCommand("agent-gateway")
}

func newServeGatewayCommand() *cobra.Command {
	return newGatewayCommand("serve-gateway")
}

func newGatewayCommand(name string) *cobra.Command {
	var listen, credentialPath string

	command := &cobra.Command{
		Use:   name,
		Short: "Provide restricted OpenRouter access to the isolated agent",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			data, err := workerprocess.ReadFile(credentialPath, 4096)
			if err != nil {
				return fmt.Errorf("read OpenRouter credential: %w", err)
			}

			credential := strings.TrimSpace(string(data))
			if credential == "" || strings.ContainsAny(credential, " \t\r\n\x00") {
				return errInvalidProviderCredential
			}

			server := http.Server{
				Addr: listen, Handler: agentGateway(credential, http.DefaultTransport),
				ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
				WriteTimeout: 11 * time.Minute, IdleTimeout: 30 * time.Second,
			}

			return server.ListenAndServe()
		},
	}
	command.Flags().StringVar(&listen, "listen", "127.0.0.1:8081", "Address reachable only by the isolated agent")
	command.Flags().StringVar(&credentialPath, "credential", "", "Private OpenRouter key file mounted in the gateway")
	requireFlags(command, "credential")

	return command
}

func agentGateway(credential string, transport http.RoundTripper) http.Handler {
	proxy := &httputil.ReverseProxy{
		Transport: transport, FlushInterval: -1,
		Rewrite: func(request *httputil.ProxyRequest) {
			request.Out.URL.Scheme = "https"
			request.Out.URL.Host = openRouterHost
			request.Out.Host = openRouterHost
			request.Out.Header = make(http.Header)
			request.Out.Header.Set("Accept", request.In.Header.Get("Accept"))
			request.Out.Header.Set("Content-Type", request.In.Header.Get("Content-Type"))
			request.Out.Header.Set("Authorization", "Bearer "+credential)
		},
	}

	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/health":
			writer.WriteHeader(http.StatusNoContent)
		case request.URL.RawQuery == "" && request.URL.RawPath == "" &&
			((request.Method == http.MethodPost && request.URL.Path == "/api/v1/chat/completions") ||
				(request.Method == http.MethodGet && request.URL.Path == "/api/v1/models")):
			request.Body = http.MaxBytesReader(writer, request.Body, maxProviderBodyBytes)
			proxy.ServeHTTP(writer, request)
		default:
			http.NotFound(writer, request)
		}
	})
}
