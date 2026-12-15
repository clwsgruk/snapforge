package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultGitHubAPIURL = "https://api.github.com/"
	operatorAppSlug     = "snapforge-operator"
	tokenRefreshWindow  = 5 * time.Minute
)

var (
	errAppConfig         = errors.New("invalid operator App configuration")
	errAppKey            = errors.New("invalid operator App private key")
	errAppIdentity       = errors.New("operator App identity verification failed")
	errGitHubResponse    = errors.New("GitHub API request failed")
	errInstallationToken = errors.New("invalid operator App installation token")
)

// AppOptions identifies the operator App installation used by the dashboard.
// APIURL and Transport are optional adapters for GitHub Enterprise and tests.
type AppOptions struct {
	AppID          int64
	InstallationID int64
	Repository     string
	PrivateKey     []byte
	APIURL         string
	Transport      http.RoundTripper
	Now            func() time.Time
}

// AppAuth mints and caches operator App installation tokens. It never reads
// credentials from the environment or the gh CLI.
type AppAuth struct {
	appID          int64
	installationID int64
	repository     string
	privateKey     *rsa.PrivateKey
	apiURL         string
	transport      http.RoundTripper
	http           *http.Client
	now            func() time.Time

	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

// NewAppAuth parses an RSA PEM key and constructs an operator App authenticator.
func NewAppAuth(options AppOptions) (*AppAuth, error) {
	if options.AppID <= 0 || options.InstallationID <= 0 {
		return nil, fmt.Errorf("%w: App and installation IDs must be positive", errAppConfig)
	}

	if options.Repository == "" {
		return nil, fmt.Errorf("%w: repository must not be empty", errAppConfig)
	}

	privateKey, err := ParseRSAPrivateKey(options.PrivateKey)
	if err != nil {
		return nil, err
	}

	apiURL := options.APIURL
	if apiURL == "" {
		apiURL = defaultGitHubAPIURL
	}

	if !strings.HasSuffix(apiURL, "/") {
		apiURL += "/"
	}

	_, err = url.ParseRequestURI(apiURL)
	if err != nil {
		return nil, fmt.Errorf("parse GitHub API URL: %w", err)
	}

	transport := options.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}

	now := options.Now
	if now == nil {
		now = time.Now
	}

	return &AppAuth{
		appID: options.AppID, installationID: options.InstallationID, repository: options.Repository,
		privateKey: privateKey, apiURL: apiURL, transport: transport, http: &http.Client{Transport: transport}, now: now,
	}, nil
}

// ParseRSAPrivateKey strictly decodes one PKCS#1 or PKCS#8 RSA private key.
func ParseRSAPrivateKey(data []byte) (*rsa.PrivateKey, error) {
	// pem.Decode skips arbitrary preambles, including malformed earlier blocks.
	data = bytes.TrimSpace(data)
	begin := []byte("-----BEGIN ")

	block, rest := pem.Decode(data)
	if block == nil || !bytes.HasPrefix(data, begin) || bytes.Count(data, begin) != 1 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("%w: expected one PEM private key", errAppKey)
	}

	var (
		key any
		err error
	)

	switch block.Type {
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	default:
		return nil, fmt.Errorf("%w: expected an RSA PRIVATE KEY or PRIVATE KEY PEM block", errAppKey)
	}

	if err != nil {
		return nil, fmt.Errorf("%w: parse: %w", errAppKey, err)
	}

	privateKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%w: key is not RSA", errAppKey)
	}

	if err := privateKey.Validate(); err != nil {
		return nil, fmt.Errorf("%w: validate: %w", errAppKey, err)
	}

	return privateKey, nil
}

// Verify checks the App identity, installation identity and configured
// repository access. It must succeed before the dashboard starts serving.
func (a *AppAuth) Verify(ctx context.Context) error {
	jwt, err := a.appJWT()
	if err != nil {
		return err
	}

	var app struct {
		ID   int64  `json:"id"`
		Slug string `json:"slug"`
	}

	if err := a.get(ctx, jwt, "app", &app); err != nil {
		return fmt.Errorf("verify operator App: %w", err)
	}

	if app.ID != a.appID || app.Slug != operatorAppSlug {
		return fmt.Errorf("%w: got App id %d slug %q", errAppIdentity, app.ID, app.Slug)
	}

	var installation struct {
		ID    int64 `json:"id"`
		AppID int64 `json:"app_id"`
	}

	path := "app/installations/" + strconv.FormatInt(a.installationID, 10)
	if err := a.get(ctx, jwt, path, &installation); err != nil {
		return fmt.Errorf("verify operator App installation: %w", err)
	}

	if installation.ID != a.installationID || installation.AppID != a.appID {
		return fmt.Errorf("%w: got installation id %d App id %d", errAppIdentity, installation.ID, installation.AppID)
	}

	token, err := a.installationToken(ctx)
	if err != nil {
		return err
	}

	var repository struct {
		FullName string `json:"full_name"`
	}

	if err := a.get(ctx, token, "repos/"+a.repository, &repository); err != nil {
		return fmt.Errorf("verify operator App repository access: %w", err)
	}

	if repository.FullName != a.repository {
		return fmt.Errorf("%w: got repository %q", errAppIdentity, repository.FullName)
	}

	return nil
}

// Client returns a GitHub API client with an installation token that is fresh
// for at least the refresh window. Call it for each polling cycle.
func (a *AppAuth) Client(ctx context.Context) (*Client, error) {
	token, err := a.installationToken(ctx)
	if err != nil {
		return nil, err
	}

	client, err := NewWithToken(Options{AuthToken: token, Transport: a.transport})
	if err != nil {
		return nil, fmt.Errorf("create operator GitHub client: %w", err)
	}

	return client, nil
}

func (a *AppAuth) installationToken(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.token != "" && a.now().Add(tokenRefreshWindow).Before(a.expiresAt) {
		return a.token, nil
	}

	jwt, err := a.appJWT()
	if err != nil {
		return "", err
	}

	path := "app/installations/" + strconv.FormatInt(a.installationID, 10) + "/access_tokens"

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.apiURL+path, nil)
	if err != nil {
		return "", fmt.Errorf("create installation token request: %w", err)
	}

	request.Header.Set("Authorization", "Bearer "+jwt)
	request.Header.Set("Accept", "application/vnd.github+json")

	response, err := a.http.Do(request)
	if err != nil {
		return "", fmt.Errorf("mint operator App installation token: %w", err)
	}

	defer func() { _ = response.Body.Close() }() // The response is fully decoded before return.

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20)) // Best-effort connection reuse; the status is authoritative.

		return "", fmt.Errorf("%w: mint operator App installation token: %s", errGitHubResponse, response.Status)
	}

	var result struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}

	decoder := json.NewDecoder(io.LimitReader(response.Body, 1<<20))
	if err := decoder.Decode(&result); err != nil {
		return "", fmt.Errorf("decode operator App installation token: %w", err)
	}

	if result.Token == "" || !result.ExpiresAt.After(a.now()) {
		return "", fmt.Errorf("%w: response is empty or already expired", errInstallationToken)
	}

	a.token, a.expiresAt = result.Token, result.ExpiresAt

	return a.token, nil
}

func (a *AppAuth) appJWT() (string, error) {
	header, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		return "", fmt.Errorf("encode operator App JWT header: %w", err)
	}

	now := a.now()

	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": strconv.FormatInt(a.appID, 10),
	})
	if err != nil {
		return "", fmt.Errorf("encode operator App JWT claims: %w", err)
	}

	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := crypto.SHA256.New()
	_, _ = digest.Write([]byte(unsigned)) // A hash.Write never returns an error.

	signature, err := rsa.SignPKCS1v15(nil, a.privateKey, crypto.SHA256, digest.Sum(nil))
	if err != nil {
		return "", fmt.Errorf("sign operator App JWT: %w", err)
	}

	return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (a *AppAuth) get(ctx context.Context, token, path string, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.apiURL+path, nil)
	if err != nil {
		return fmt.Errorf("create GitHub request: %w", err)
	}

	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/vnd.github+json")

	response, err := a.http.Do(request)
	if err != nil {
		return err
	}

	defer func() { _ = response.Body.Close() }() // The response is fully decoded before return.

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20)) // Best-effort connection reuse; the status is authoritative.

		return fmt.Errorf("%w: %s", errGitHubResponse, response.Status)
	}

	decoder := json.NewDecoder(io.LimitReader(response.Body, 1<<20))
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode GitHub response: %w", err)
	}

	return nil
}
