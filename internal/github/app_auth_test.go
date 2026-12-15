package github

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

func TestParseRSAPrivateKeyRejectsArbitraryInput(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		data := hegel.Draw(ht, hegel.Binary(0, 256))

		key, err := ParseRSAPrivateKey(data)
		if err == nil || key != nil {
			ht.Fatalf("ParseRSAPrivateKey(%q) accepted arbitrary input", data)
		}
	})
}

func TestAppJWTClaimsAndSignature(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate test RSA key: %v", err)
	}

	hegel.Test(t, func(ht *hegel.T) {
		appID := hegel.Draw(ht, hegel.Integers[int64](1, 1<<31))
		now := time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_600_000_000, 2_000_000_000)), 0).UTC()
		auth := &AppAuth{appID: appID, privateKey: privateKey, now: func() time.Time { return now }}

		token, err := auth.appJWT()
		if err != nil {
			ht.Fatalf("appJWT: %v", err)
		}

		parts := strings.Split(token, ".")
		if len(parts) != 3 {
			ht.Fatalf("JWT has %d segments", len(parts))
		}

		headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
		if err != nil {
			ht.Fatalf("decode JWT header: %v", err)
		}

		var header struct {
			Algorithm string `json:"alg"`
			Type      string `json:"typ"`
		}

		if err := json.Unmarshal(headerJSON, &header); err != nil {
			ht.Fatalf("decode JWT header JSON: %v", err)
		}

		claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil {
			ht.Fatalf("decode JWT claims: %v", err)
		}

		var claims struct {
			Issuer   string `json:"iss"`
			IssuedAt int64  `json:"iat"`
			Expiry   int64  `json:"exp"`
		}

		if err := json.Unmarshal(claimsJSON, &claims); err != nil {
			ht.Fatalf("decode JWT claims JSON: %v", err)
		}

		if header.Algorithm != "RS256" || header.Type != "JWT" || claims.Issuer != strconv.FormatInt(appID, 10) ||
			claims.IssuedAt != now.Add(-time.Minute).Unix() || claims.Expiry != now.Add(9*time.Minute).Unix() {
			ht.Fatalf("JWT header/claims = %+v %+v", header, claims)
		}

		signature, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil {
			ht.Fatalf("decode JWT signature: %v", err)
		}

		digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if err := rsa.VerifyPKCS1v15(&privateKey.PublicKey, crypto.SHA256, digest[:], signature); err != nil {
			ht.Fatalf("verify JWT signature: %v", err)
		}
	})
}

func TestMalformedKeyErrorsNeverContainKeyMaterial(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		material := hegel.Draw(ht, hegel.Binary(32, 128))
		encoded := base64.StdEncoding.EncodeToString(material)
		input := []byte("-----BEGIN PRIVATE KEY-----\n" + encoded + "\n-----END PRIVATE KEY-----\n")

		_, err := ParseRSAPrivateKey(input)
		if err == nil {
			ht.Fatal("malformed private key was accepted")
		}

		if strings.Contains(err.Error(), encoded) || strings.Contains(err.Error(), string(material)) {
			ht.Fatalf("key error contains key material: %v", err)
		}
	})
}

func TestTokenExchangeErrorsNeverContainResponseSecrets(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate test RSA key: %v", err)
	}

	var (
		mu     sync.Mutex
		secret string
	)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		body := secret
		mu.Unlock()
		http.Error(writer, `{"token":"`+body+`","access_token":"`+body+`"}`, http.StatusBadRequest)
	}))
	defer server.Close()

	hegel.Test(t, func(ht *hegel.T) {
		mu.Lock()
		secret = hegel.Draw(ht, hegel.Text().MinSize(24).MaxSize(80))
		bodySecret := secret
		mu.Unlock()

		auth := &AppAuth{
			appID: 5993321, installationID: 187507950, privateKey: privateKey, apiURL: server.URL + "/",
			http: server.Client(), now: time.Now,
		}

		_, err := auth.installationToken(ht.Context())
		if err == nil {
			ht.Fatal("token exchange unexpectedly succeeded")
		}

		if strings.Contains(err.Error(), bodySecret) {
			ht.Fatalf("token exchange error contains response secret: %v", err)
		}
	})
}

func TestAppAuthVerifiesIdentityAndRefreshesInstallationToken(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate test RSA key: %v", err)
	}

	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
	now := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)

	var (
		mu        sync.Mutex
		exchanges int
	)

	currentTime := func() time.Time {
		mu.Lock()
		defer mu.Unlock()

		return now
	}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")

		switch request.URL.Path {
		case "/app":
			verifyAppJWT(t, request, &privateKey.PublicKey, 5993321)
			writeTestJSON(t, writer, `{"id":5993321,"slug":"snapforge-operator","name":"ignored by the adapter"}`)
		case "/app/installations/187507950":
			verifyAppJWT(t, request, &privateKey.PublicKey, 5993321)
			writeTestJSON(t, writer, `{"id":187507950,"app_id":5993321,"account":{"login":"clwsgruk"}}`)
		case "/app/installations/187507950/access_tokens":
			verifyAppJWT(t, request, &privateKey.PublicKey, 5993321)
			mu.Lock()
			exchanges++
			tokenNumber := exchanges
			mu.Unlock()
			writeTestJSON(t, writer, `{"token":"installation-token-%d","expires_at":%q,"permissions":{"contents":"read"}}`, tokenNumber, currentTime().Add(time.Hour).Format(time.RFC3339))
		case "/repos/clwsgruk/snapforge":
			if request.Header.Get("Authorization") != "Bearer installation-token-1" {
				t.Errorf("repository authorization = %q", request.Header.Get("Authorization"))
			}

			writeTestJSON(t, writer, `{"full_name":"clwsgruk/snapforge","private":false}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	auth, err := NewAppAuth(AppOptions{
		AppID: 5993321, InstallationID: 187507950, Repository: "clwsgruk/snapforge", PrivateKey: keyPEM,
		APIURL: server.URL, Transport: serverTransport{target: mustParseURL(t, server.URL)}, Now: currentTime,
	})
	if err != nil {
		t.Fatalf("NewAppAuth: %v", err)
	}

	if err := auth.Verify(t.Context()); err != nil {
		t.Fatalf("Verify: %v", err)
	}

	client, err := auth.Client(t.Context())
	if err != nil || client == nil {
		t.Fatalf("Client: client=%v err=%v", client, err)
	}

	mu.Lock()
	initialExchanges := exchanges
	mu.Unlock()

	if initialExchanges != 1 {
		t.Fatalf("installation token exchanges = %d, want 1", initialExchanges)
	}

	mu.Lock()
	now = now.Add(56 * time.Minute)
	mu.Unlock()

	if _, err := auth.Client(t.Context()); err != nil {
		t.Fatalf("refresh Client: %v", err)
	}

	mu.Lock()
	refreshedExchanges := exchanges
	mu.Unlock()

	if refreshedExchanges != 2 {
		t.Fatalf("exchanges after entering refresh window = %d, want 2", refreshedExchanges)
	}
}

func verifyAppJWT(t *testing.T, request *http.Request, publicKey *rsa.PublicKey, appID int64) {
	t.Helper()

	if request.Method == http.MethodPost && request.ContentLength != 0 {
		t.Errorf("installation token exchange body length = %d, want 0", request.ContentLength)
	}

	parts := strings.Split(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "), ".")
	if len(parts) != 3 {
		t.Errorf("App authorization is not a JWT: %q", request.Header.Get("Authorization"))

		return
	}

	signed := parts[0] + "." + parts[1]
	digest := sha256.Sum256([]byte(signed))

	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature) != nil {
		t.Errorf("App JWT signature is invalid: %v", err)
	}

	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Errorf("decode App JWT claims: %v", err)

		return
	}

	var claims struct {
		Issuer string `json:"iss"`
		Expiry int64  `json:"exp"`
	}

	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		t.Errorf("App JWT claims: %v", err)
	}

	if claims.Issuer != strconv.FormatInt(appID, 10) || claims.Expiry <= 0 {
		t.Errorf("App JWT claims = %+v", claims)
	}
}

func writeTestJSON(t *testing.T, writer http.ResponseWriter, format string, args ...any) {
	t.Helper()

	if _, err := fmt.Fprintf(writer, format, args...); err != nil {
		t.Errorf("write test response: %v", err)
	}
}

func mustParseURL(t *testing.T, value string) *url.URL {
	t.Helper()

	parsed, err := url.Parse(value)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}

	return parsed
}

func TestSingleRSAKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}

	other, err := x509.MarshalPKCS8PrivateKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}

	encode := func(label string, der []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: label, Bytes: der}))
	}
	for label, der := range map[string][]byte{"RSA PRIVATE KEY": x509.MarshalPKCS1PrivateKey(key), "PRIVATE KEY": pkcs8} {
		valid := encode(label, der)
		for _, text := range []string{valid, strings.ReplaceAll(valid, "\n", "\r\n")} {
			got, err := ParseRSAPrivateKey([]byte(text))
			if err != nil || !key.Equal(got) {
				t.Fatalf("%s round trip: %v", label, err)
			}
		}

		for _, bad := range []string{"junk\n" + valid, valid + "junk", valid + valid, "-----BEGIN PRIVATE KEY-----\n" + valid, encode("PUBLIC KEY", der), encode(label, other)} {
			if _, err := NewAppAuth(AppOptions{AppID: 1, InstallationID: 1, Repository: "owner/controller", PrivateKey: []byte(bad)}); !errors.Is(err, errAppKey) {
				t.Fatalf("malformed %s accepted or wrong error: %v", label, err)
			}
		}

		hegel.Test(t, func(ht *hegel.T) {
			n := hegel.Draw(ht, hegel.Integers(0, len(der)-1))
			if got, err := ParseRSAPrivateKey([]byte(encode(label, der[:n]))); !errors.Is(err, errAppKey) || got != nil {
				ht.Fatalf("%s truncated at %d: %v", label, n, err)
			}
		})
	}
}
