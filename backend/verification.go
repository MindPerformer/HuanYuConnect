package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go"
)

const challengeTTL = 5 * time.Minute

func (a *App) verificationRoutes(m *http.ServeMux) error {
	m.HandleFunc("GET /api/v1/challenge", a.challenge)
	m.HandleFunc("POST /api/v1/challenge", a.challenge)
	m.HandleFunc("POST /api/v1/challenge/verify", a.challenge)
	m.HandleFunc("GET /api/v1/challenge/audio/{token}", a.challenge)
	m.HandleFunc("POST /api/v1/admin/settings/sentinel/test", a.require("settings.security", a.testSentinel))
	const preview = "/api/v1/admin/settings/sentinel/{mode}/challenge"
	for _, route := range []string{"GET " + preview, "POST " + preview, "POST " + preview + "/verify", "GET " + preview + "/audio/{token}"} {
		m.HandleFunc(route, a.require("settings.security", a.previewSentinel))
	}
	return nil
}

func (a *App) challenge(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r.Context(), "challenge:"+a.ip(r), 60, time.Minute) {
		fail(w, 429, "rate_limited")
		return
	}
	s := a.settings()
	if s.Captcha == sentinelV1 || s.Captcha == sentinelV2 {
		a.sentinelWidget(w, r, s.Captcha, nil)
		return
	}
	if s.Captcha != "altcha" || r.Method != http.MethodGet || r.URL.Path != "/api/v1/challenge" {
		fail(w, 404, "not_found")
		return
	}

	// A per-challenge key lets any instance consume the proof atomically,
	// without a long-lived signing key on disk or a replay blacklist.
	key := token()
	expires := time.Now().Add(challengeTTL)
	c, err := altcha.CreateChallenge(altcha.ChallengeOptions{HMACKey: key, Expires: &expires, MaxNumber: 100_000})
	if err != nil || a.rdb.Set(r.Context(), "captcha:local:"+c.Signature, key, challengeTTL).Err() != nil {
		fail(w, 503, "captcha_unavailable")
		return
	}
	respond(w, 200, c)
}

func (a *App) captchaOK(r *http.Request, scene, payload string) bool {
	s := a.settings()
	var required bool
	switch scene {
	case "login":
		required = s.CaptchaLogin
	case "register":
		required = s.CaptchaRegister
	default:
		return false
	}
	if s.Captcha == "off" || !required {
		return true
	}
	if payload == "" || len(payload) > 32<<10 {
		return false
	}
	switch s.Captcha {
	case "altcha":
		var p altcha.Payload
		b, err := base64.StdEncoding.DecodeString(payload)
		if err != nil || json.Unmarshal(b, &p) != nil || len(p.Signature) != 64 {
			return false
		}
		key, err := a.rdb.GetDel(r.Context(), "captcha:local:"+p.Signature).Result()
		if err != nil {
			return false
		}
		ok, err := altcha.VerifySolutionSafe(p, key, true)
		return err == nil && ok
	case sentinelV1, sentinelV2:
		cfg := loadSentinel(s.Captcha)
		if cfg == nil || a.rdb.GetDel(r.Context(), cfg.proofKey(payload)).Err() != nil {
			return false
		}
		return a.verifySentinel(r, cfg, payload)
	default:
		return false
	}
}
