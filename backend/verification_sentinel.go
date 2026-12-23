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
	"time"
)

const (
	sentinelV1 = "sentinel" // Existing installations store this value.
	sentinelV2 = "sentinel-v2"
)

// Credentials stay in the backend environment, outside Settings and audit logs.
type sentinelSettings struct {
	origin, key, version    string
	serverKey, serverSecret string
}

func loadSentinel(mode string) *sentinelSettings {
	s := &sentinelSettings{
		origin: strings.TrimRight(strings.TrimSpace(os.Getenv("HYC_SENTINEL_URL")), "/"),
		key:    strings.TrimSpace(os.Getenv("HYC_SENTINEL_KEY")),
	}
	u, err := url.Parse(s.origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !validSentinelKey(s.key) {
		return nil
	}
	switch mode {
	case sentinelV1:
		s.version = "v1"
	case sentinelV2:
		s.version = "v2"
		s.serverKey = strings.TrimSpace(os.Getenv("HYC_SENTINEL_SERVER_KEY"))
		s.serverSecret = os.Getenv("HYC_SENTINEL_SERVER_SECRET")
		if !validSentinelKey(s.serverKey) || strings.TrimSpace(s.serverSecret) == "" {
			return nil
		}
	default:
		return nil
	}
	return s
}

func validSentinelKey(key string) bool {
	return strings.HasPrefix(key, "key_") && len(key) > 4 && !strings.ContainsAny(key, ": \r\n\t")
}

func (s *sentinelSettings) proofKey(payload string) string {
	return "captcha:sentinel:" + s.version + ":" + digest(payload)
}

var sentinelHTTP = &http.Client{
	Timeout:       6 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (a *App) sentinelRequest(r *http.Request, s *sentinelSettings, path string, data any) []byte {
	method := http.MethodGet
	var body io.Reader
	if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			return nil
		}
		body, method = bytes.NewReader(b), http.MethodPost
	}
	req, err := http.NewRequestWithContext(r.Context(), method, s.origin+"/"+s.version+"/"+path, body)
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	if path == "verify/signature" && s.version == "v2" {
		// Restricted key rules apply to our server, not the visitor.
		req.SetBasicAuth(s.serverKey, s.serverSecret)
	} else {
		req.Header.Set("Authorization", "Bearer "+s.key)
		req.Header.Set("Origin", a.baseURL)
		req.Header.Set("User-Agent", r.UserAgent())
		req.Header.Set("Accept-Language", r.Header.Get("Accept-Language"))
		req.Header.Set("X-Forwarded-For", a.ip(r))
	}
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

func (a *App) sentinelChallenge(r *http.Request, s *sentinelSettings, base string, body any) map[string]any {
	var c map[string]any
	dec := json.NewDecoder(bytes.NewReader(a.sentinelRequest(r, s, "challenge", body)))
	dec.UseNumber()
	if dec.Decode(&c) != nil {
		return nil
	}
	if his, ok := c["his"].(map[string]any); ok {
		if body != nil || his["url"] == nil {
			return nil
		}
		return map[string]any{"his": map[string]string{"url": base}}
	}
	if c["signature"] == nil || (c["parameters"] == nil && (s.version == "v2" || c["challenge"] == nil)) {
		return nil
	}
	// Widget v3 applies JSON configuration after the legacy response header.
	// Keep all requests same-origin and never collect account form fields.
	cfg, _ := c["configuration"].(map[string]any)
	timeZone, _ := cfg["serverVerificationTimeZone"].(bool)
	c["configuration"] = map[string]any{
		"verifyUrl": base + "/verify", "serverVerificationFields": false,
		"serverVerificationTimeZone": timeZone,
	}
	if code, ok := c["codeChallenge"].(map[string]any); ok {
		if audio, ok := code["audio"].(string); ok && !strings.HasPrefix(audio, "data:") {
			delete(code, "audio")
			if u, err := url.Parse(audio); err == nil {
				if _, t, found := strings.Cut(u.Path, "/"+s.version+"/challenge/audio/"); found && validAudioToken(t) {
					code["audio"] = base + "/audio/" + url.PathEscape(t)
				}
			}
		}
	}
	return c
}

func validAudioToken(t string) bool {
	return t != "" && t != "." && t != ".." && !strings.ContainsAny(t, "/\\") && len(t) <= 4096
}

func (a *App) previewSentinel(w http.ResponseWriter, r *http.Request, admin *User) {
	if !a.allow(r.Context(), fmt.Sprintf("sentinel-preview:%d", admin.ID), 40, time.Minute) {
		fail(w, 429, "rate_limited")
		return
	}
	a.sentinelWidget(w, r, r.PathValue("mode"), admin)
}

// Only widget data is forwarded; the account form and cookies stay on this site.
type sentinelSubmission struct {
	Payload  string          `json:"payload,omitempty"`
	Code     string          `json:"code,omitempty"`
	HIS      json.RawMessage `json:"his,omitempty"`
	TimeZone string          `json:"timeZone,omitempty"`
}

func (a *App) sentinelWidget(w http.ResponseWriter, r *http.Request, mode string, admin *User) {
	s := loadSentinel(mode)
	if s == nil {
		fail(w, 503, "sentinel_unavailable")
		return
	}
	base := "/api/v1/challenge"
	if admin != nil {
		base = "/api/v1/admin/settings/sentinel/" + mode + "/challenge"
	}
	if t := r.PathValue("token"); t != "" {
		if validAudioToken(t) {
			path := "challenge/audio/" + url.PathEscape(t)
			if lang := r.URL.Query().Get("language"); lang != "" {
				path += "?language=" + url.QueryEscape(lang)
			}
			b := a.sentinelRequest(r, s, path, nil)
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
		var in sentinelSubmission
		if !decode(w, r, &in) {
			return
		}
		if r.URL.Path == base+"/verify" {
			a.sentinelVerifyWidget(w, r, s, in, admin)
			return
		}
		body = map[string]json.RawMessage{"his": in.HIS}
	}
	c := a.sentinelChallenge(r, s, base, body)
	if c == nil {
		fail(w, 503, "captcha_unavailable")
		return
	}
	if s.version == "v1" {
		w.Header().Set("X-Altcha-Config", `{"verifyUrl":"`+base+`/verify"}`)
	}
	respond(w, 200, c)
}

func (a *App) sentinelVerifyWidget(w http.ResponseWriter, r *http.Request, s *sentinelSettings, in sentinelSubmission, admin *User) {
	var result struct {
		Verified bool   `json:"verified"`
		Payload  string `json:"payload"`
	}
	if in.Payload == "" || json.Unmarshal(a.sentinelRequest(r, s, "verify", in), &result) != nil {
		fail(w, 503, "captcha_unavailable")
		return
	}
	if result.Verified {
		if result.Payload == "" || len(result.Payload) > 32<<10 {
			fail(w, 503, "captcha_unavailable")
			return
		}
		if admin != nil {
			// Preview checks the complete chain without minting a login proof.
			if !a.verifySentinel(r, s, result.Payload) {
				fail(w, 503, "sentinel_unavailable")
				return
			}
			a.audit(r, admin.ID, "settings.sentinel.test", r.PathValue("mode"))
		} else if a.rdb.Set(r.Context(), s.proofKey(result.Payload), "1", challengeTTL).Err() != nil {
			fail(w, 503, "captcha_unavailable")
			return
		}
	}
	respond(w, 200, result)
}

func (a *App) verifySentinel(r *http.Request, s *sentinelSettings, payload string) bool {
	var result struct {
		Verified         bool
		APIKey           string
		VerificationData struct {
			Verified       bool
			Expire         int64
			Classification string
		}
	}
	b := a.sentinelRequest(r, s, "verify/signature", map[string]string{"payload": payload})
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
	s := loadSentinel(sentinelV1)
	if s == nil || a.sentinelChallenge(r, s, "/api/v1/challenge", nil) == nil {
		fail(w, 503, "sentinel_unavailable")
		return
	}
	a.audit(r, u.ID, "settings.sentinel.test", "sentinel")
	respond(w, 200, map[string]bool{"ok": true})
}
