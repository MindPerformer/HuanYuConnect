package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestSentinelV2Readiness(t *testing.T) {
	a := &App{}
	a.config.Store(&Settings{Captcha: "off"})
	admin := &User{Permissions: []string{"settings.security"}}
	t.Setenv("HYC_SENTINEL_URL", "https://sentinel.example.org")
	t.Setenv("HYC_SENTINEL_KEY", "key_widget")
	secret := token()
	for _, tc := range []struct {
		name, serverKey, secret string
		ready                   bool
	}{
		{"same ID", "key_widget", secret, true},
		{"distinct IDs", "key_server", secret, true},
		{"missing server ID", "", secret, false},
		{"invalid server ID", "invalid", secret, false},
		{"missing secret", "key_widget", " ", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HYC_SENTINEL_SERVER_KEY", tc.serverKey)
			t.Setenv("HYC_SENTINEL_SERVER_SECRET", tc.secret)
			w := httptest.NewRecorder()
			a.configView(w, httptest.NewRequest("GET", "/api/v1/admin/settings", nil), admin)
			var data map[string]any
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || data["sentinelReady"] != true || data["sentinelV2Ready"] != tc.ready {
				t.Fatal("unexpected admin readiness")
			}
			if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "key_widget") {
				t.Fatal("configuration values exposed")
			}
		})
	}
}

func TestSentinelVersions(t *testing.T) {
	secret := token()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("browser cookie forwarded")
		}
		if r.URL.Path == "/base/v2/verify/signature" {
			id, pass, ok := r.BasicAuth()
			if !ok || id != "key_server" || pass != secret || r.Header.Get("X-Forwarded-For") != "" {
				t.Error("incorrect server authentication or client IP forwarded to restricted endpoint")
			}
		} else if r.Header.Get("Authorization") != "Bearer key_widget" {
			t.Error("missing public key or server credentials used for widget")
		}
		var in map[string]any
		if r.Method == "POST" && json.NewDecoder(r.Body).Decode(&in) != nil {
			t.Error("invalid JSON")
		}
		switch r.URL.Path {
		case "/base/v2/challenge":
			if r.Method == "GET" {
				respond(w, 200, map[string]any{"his": map[string]string{"url": "/base/v2/challenge"}})
				return
			}
			if len(in) != 1 || in["his"] == nil {
				t.Error("unexpected HIS body")
			}
			respond(w, 200, map[string]any{
				"parameters": map[string]string{"algorithm": "PBKDF2/SHA-256"}, "signature": "signature",
				"configuration": map[string]any{"verifyUrl": "/base/v2/verify", "serverVerificationFields": true, "serverVerificationTimeZone": true},
				"codeChallenge": map[string]string{"audio": "/base/v2/challenge/audio/sample.wav?apiKey=key_widget"},
			})
		case "/base/v2/challenge/audio/sample.wav":
			if r.URL.RawQuery != "language=en" {
				t.Error("audio language not forwarded")
			}
			w.Write([]byte("audio"))
		case "/base/v1/verify/signature", "/base/v2/verify/signature":
			if len(in) != 1 || in["payload"] == nil {
				t.Error("expected only the signed payload")
			}
			id, class, expire := "key_widget", "NEUTRAL", time.Now().Unix()+300
			switch in["payload"] {
			case "wrongKey":
				id = "key_other"
			case "expired":
				expire -= 301
			case "bad":
				class = "BAD"
			case "denied":
				w.WriteHeader(403)
				return
			}
			respond(w, 200, map[string]any{"apiKey": id, "verified": true, "verificationData": map[string]any{"verified": in["payload"] != "unverified", "expire": expire, "classification": class}})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	t.Setenv("HYC_SENTINEL_URL", upstream.URL+"/base/")
	t.Setenv("HYC_SENTINEL_KEY", "key_widget")
	t.Setenv("HYC_SENTINEL_SERVER_KEY", "key_server")
	t.Setenv("HYC_SENTINEL_SERVER_SECRET", "")
	if loadSentinel(sentinelV2) != nil || loadSentinel(sentinelV1) == nil {
		t.Fatal("incorrect configuration gating")
	}
	t.Setenv("HYC_SENTINEL_SERVER_SECRET", secret)
	a := &App{baseURL: "https://example.org"}
	const base = "/api/v1/challenge"
	r := httptest.NewRequest("GET", base, nil)
	r.AddCookie(&http.Cookie{Name: "test", Value: "private"})
	s := loadSentinel(sentinelV2)
	if s == nil {
		t.Fatal("v2 not configured")
	}
	if a.sentinelChallenge(r, s, base, nil)["his"].(map[string]string)["url"] != base {
		t.Fatal("HIS URL")
	}
	w := httptest.NewRecorder()
	post := httptest.NewRequest("POST", base, strings.NewReader(`{"his":{},"fields":{"username":"private"}}`))
	post.Header.Set("Content-Type", "application/json")
	a.sentinelWidget(w, post, sentinelV2, nil)
	var c struct {
		Configuration struct {
			VerifyURL                                            string
			ServerVerificationTimeZone, ServerVerificationFields bool
		}
		CodeChallenge struct{ Audio string }
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || c.Configuration.VerifyURL != base+"/verify" || !c.Configuration.ServerVerificationTimeZone || c.Configuration.ServerVerificationFields || c.CodeChallenge.Audio != base+"/audio/sample.wav" || w.Header().Get("X-Altcha-Config") != "" {
		t.Fatal("v2 challenge proxy")
	}
	audio := httptest.NewRequest("GET", c.CodeChallenge.Audio+"?language=en", nil)
	audio.SetPathValue("token", "sample.wav")
	w = httptest.NewRecorder()
	a.sentinelWidget(w, audio, sentinelV2, nil)
	if w.Body.String() != "audio" {
		t.Fatal("audio proxy")
	}
	for _, mode := range []string{sentinelV1, sentinelV2} {
		for _, value := range []string{"valid", "unverified", "expired", "bad", "wrongKey", "denied"} {
			if a.verifySentinel(r, loadSentinel(mode), value) != (value == "valid") {
				t.Fatalf("%s: %s", mode, value)
			}
		}
	}
}

func TestSentinelV2OneUse(t *testing.T) {
	addr := os.Getenv("HYC_TEST_REDIS_URL")
	if addr == "" {
		t.Skip("requires isolated Redis")
	}
	opts, err := redis.ParseURL(addr)
	if err != nil {
		t.Fatal("invalid test Redis URL")
	}
	proof := token()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/verify":
			var in map[string]any
			if json.NewDecoder(r.Body).Decode(&in) != nil || len(in) != 2 || in["timeZone"] != "UTC" || in["payload"] != "solution" {
				t.Error("wrong widget request")
			}
			respond(w, 200, map[string]any{"verified": true, "payload": proof})
		case "/v2/verify/signature":
			respond(w, 200, map[string]any{"apiKey": "key_widget", "verified": true, "verificationData": map[string]any{"verified": true, "expire": time.Now().Unix() + 300}})
		default:
			t.Error("wrong API version")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	t.Setenv("HYC_SENTINEL_URL", server.URL)
	t.Setenv("HYC_SENTINEL_KEY", "key_widget")
	t.Setenv("HYC_SENTINEL_SERVER_KEY", "key_widget")
	t.Setenv("HYC_SENTINEL_SERVER_SECRET", token())
	a := &App{rdb: redis.NewClient(opts)}
	defer a.rdb.Close()
	cfg := Settings{Captcha: sentinelV2, CaptchaLogin: true, CaptchaRegister: true}
	a.config.Store(&cfg)
	mux := http.NewServeMux()
	if err := a.verificationRoutes(mux); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/v1/challenge/verify", strings.NewReader(`{"payload":"solution","timeZone":"UTC","fields":{"username":"private"}}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), proof) {
		t.Fatal("missing verified widget response")
	}
	a.config.Store(&Settings{Captcha: sentinelV1, CaptchaLogin: true})
	if a.captchaOK(r, "login", proof) {
		t.Fatal("v1 accepted v2 proof")
	}
	a.config.Store(&cfg)
	if !a.captchaOK(r, "register", proof) || a.captchaOK(r, "login", proof) {
		t.Fatal("wrong proof lifetime")
	}
}
