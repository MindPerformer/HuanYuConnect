package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Sentinel v1 uses a public widget key. The service, not the browser,
// resolves the deployment's internal origin and checks server signatures.
type sentinelSettings struct{ origin, key string }

var loadSentinel = sync.OnceValue(func() *sentinelSettings {
	origin := strings.TrimRight(os.Getenv("HYC_SENTINEL_URL"), "/")
	key := os.Getenv("HYC_SENTINEL_KEY")
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(key, "key_") {
		return nil
	}
	return &sentinelSettings{origin, key}
})

func sentinelReady() bool { return loadSentinel() != nil }

var sentinelHTTP = &http.Client{
	Timeout:       6 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (a *App) sentinelRequest(r *http.Request, path string, data any) []byte {
	s := loadSentinel()
	if s == nil {
		return nil
	}
	method := http.MethodGet
	var body io.Reader
	if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			return nil
		}
		body, method = bytes.NewReader(b), http.MethodPost
	}
	req, err := http.NewRequestWithContext(r.Context(), method, s.origin+"/v1/"+path, body)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", a.baseURL)
	req.Header.Set("User-Agent", r.UserAgent())
	req.Header.Set("Accept-Language", r.Header.Get("Accept-Language"))
	req.Header.Set("X-Forwarded-For", a.ip(r))
	res, err := sentinelHTTP.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	const maxSize = 2 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, maxSize+1))
	if err != nil || len(b) > maxSize {
		return nil
	}
	return b
}

func (a *App) sentinelChallenge(r *http.Request, body any) map[string]any {
	var c map[string]any
	if json.Unmarshal(a.sentinelRequest(r, "challenge", body), &c) != nil {
		return nil
	}
	// Keep widget follow-up requests same-origin even for HIS and audio.
	if his, ok := c["his"].(map[string]any); ok && his["url"] != nil && body == nil {
		his["url"] = "/api/v1/challenge"
		return c
	}
	if c["signature"] == nil || (c["challenge"] == nil && c["parameters"] == nil) {
		return nil
	}
	if code, ok := c["codeChallenge"].(map[string]any); ok {
		if audio, ok := code["audio"].(string); ok && !strings.HasPrefix(audio, "data:") {
			if u, err := url.Parse(audio); err == nil {
				if _, t, found := strings.Cut(u.Path, "/v1/challenge/audio/"); found {
					code["audio"] = "/api/v1/challenge/audio/" + url.PathEscape(t)
				}
			}
		}
	}
	return c
}

func (a *App) sentinelWidget(w http.ResponseWriter, r *http.Request) {
	if t := r.PathValue("token"); t != "" {
		if t != "." && t != ".." && !strings.Contains(t, "/") && len(t) <= 4096 {
			b := a.sentinelRequest(r, "challenge/audio/"+url.PathEscape(t)+"?"+url.Values{"language": {r.URL.Query().Get("language")}}.Encode(), nil)
			if len(b) > 0 {
				w.Header().Set("Content-Type", "audio/wav")
				w.Write(b)
				return
			}
		}
		fail(w, 503, "captcha_unavailable")
		return
	}
	var body any
	if r.Method == http.MethodPost {
		ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if ct != "application/json" {
			fail(w, 415, "invalid_request")
			return
		}
		// Never forward form fields, cookies, or application credentials.
		var in struct {
			Payload string          `json:"payload,omitempty"`
			Code    string          `json:"code,omitempty"`
			HIS     json.RawMessage `json:"his,omitempty"`
		}
		if !decode(w, r, &in) {
			return
		}
		if r.URL.Path == "/api/v1/challenge/verify" {
			var result struct {
				Verified bool   `json:"verified"`
				Payload  string `json:"payload"`
			}
			if in.Payload == "" || json.Unmarshal(a.sentinelRequest(r, "verify", in), &result) != nil {
				fail(w, 503, "captcha_unavailable")
				return
			}
			if result.Verified && (result.Payload == "" || a.rdb.Set(r.Context(), "captcha:sentinel:"+digest(result.Payload), "1", challengeTTL).Err() != nil) {
				fail(w, 503, "captcha_unavailable")
				return
			}
			respond(w, 200, result)
			return
		}
		body = map[string]json.RawMessage{"his": in.HIS}
	}
	c := a.sentinelChallenge(r, body)
	if c == nil {
		fail(w, 503, "captcha_unavailable")
		return
	}
	w.Header().Set("X-Altcha-Config", `{"verifyUrl":"/api/v1/challenge/verify"}`)
	respond(w, 200, c)
}

func (a *App) verifySentinel(r *http.Request, payload string) bool {
	s := loadSentinel()
	if s == nil || a.rdb.GetDel(r.Context(), "captcha:sentinel:"+digest(payload)).Err() != nil {
		return false
	}
	var result struct {
		Verified         bool
		APIKey           string
		VerificationData struct {
			Verified       bool
			Expire         int64
			Classification string
		}
	}
	b := a.sentinelRequest(r, "verify/signature", map[string]string{"payload": payload})
	if json.Unmarshal(b, &result) != nil || !result.Verified || result.APIKey != s.key {
		return false
	}
	d := result.VerificationData
	return d.Verified && d.Expire > time.Now().Unix() && d.Classification != "BAD"
}

func (a *App) testSentinel(w http.ResponseWriter, r *http.Request, u *User) {
	if !a.allow(r.Context(), fmt.Sprintf("test-sentinel:%d", u.ID), 10, time.Minute) {
		fail(w, 429, "rate_limited")
		return
	}
	if a.sentinelChallenge(r, nil) == nil {
		fail(w, 503, "sentinel_unavailable")
		return
	}
	a.audit(r, u.ID, "settings.sentinel.test", "sentinel")
	respond(w, 200, map[string]bool{"ok": true})
}
