package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

type Settings struct {
	SiteName             string `json:"siteName"`
	SiteTitleEnabled     bool   `json:"siteTitleEnabled"`
	Registration         bool   `json:"registration"`
	AllowNonEnglishNames bool   `json:"allowNonEnglishNames"`
	AllowLongNames       bool   `json:"allowLongNames"`
	RenameEnabled        bool   `json:"renameEnabled"`
	RenameCooldown       int    `json:"renameCooldown"`
	NameProtection       int    `json:"nameProtection"`
	SkinEnabled          bool   `json:"skinEnabled"`
	SkinCooldown         int    `json:"skinCooldown"`
	SkinDailyLimit       int    `json:"skinDailyLimit"`
	SkinRetentionDays    int    `json:"skinRetentionDays"`
	SkinMaxBytes         int    `json:"skinMaxBytes"`
	SkinStorage          string `json:"skinStorage,omitempty"`
	SkinMode             string `json:"skinMode,omitempty"`
	Captcha              string `json:"captcha"`
	CaptchaRegister      bool   `json:"captchaRegister"`
	CaptchaLogin         bool   `json:"captchaLogin"`
}

const productName = "HuanYu Connect"

func (s Settings) displayName() string {
	if !s.SiteTitleEnabled {
		return productName
	}
	return productName + " | " + s.SiteName
}

func (s *Settings) normalizeBrand() error {
	s.SiteName = strings.TrimSpace(s.SiteName)
	if s.SiteTitleEnabled && s.SiteName == "" {
		return errors.New("custom title requires a server name")
	}
	if utf8.RuneCountInString(s.SiteName) > 48 || strings.ContainsAny(s.SiteName, "\r\n") || s.SiteName == productName || strings.HasPrefix(s.SiteName, productName+" |") {
		return errors.New("use a single-line server name of at most 48 characters without the product prefix")
	}
	return nil
}
func (a *App) settings() Settings { return *a.config.Load() }
func (a *App) loadSettings() error {
	cfg := Settings{
		SiteName:         env("HYC_SITE_TITLE", ""),
		SiteTitleEnabled: true,
		RenameCooldown:   2592000, NameProtection: 15 * 24 * 60 * 60,
		SkinEnabled: true, SkinCooldown: 60, SkinDailyLimit: 10, SkinMaxBytes: 262144,
		SkinRetentionDays: 7, SkinStorage: "local", SkinMode: "redirect",
		Captcha: "altcha", CaptchaRegister: true, CaptchaLogin: true,
	}
	var data []byte
	if e := a.db.QueryRow("SELECT data FROM settings WHERE id=1").Scan(&data); e != nil {
		return e
	}
	if e := json.Unmarshal(data, &cfg); e != nil {
		return e
	}
	// Older snapshots stored the entire name, without a separate visibility switch.
	cfg.SiteName = strings.TrimSpace(cfg.SiteName)
	if cfg.SiteName == productName {
		cfg.SiteName = ""
	} else {
		cfg.SiteName = strings.TrimSpace(strings.TrimPrefix(cfg.SiteName, productName+" |"))
	}
	if cfg.SiteName == "" {
		cfg.SiteTitleEnabled = false
	}
	if err := cfg.normalizeBrand(); err != nil {
		return err
	}
	a.config.Store(&cfg)
	return nil
}
func (a *App) configView(w http.ResponseWriter, r *http.Request, u *User) {
	v := struct {
		Settings
		ApiURL          string   `json:"apiUrl"`
		Stores          []string `json:"stores,omitempty"`
		SentinelReady   bool     `json:"sentinelReady"`
		SentinelV2Ready bool     `json:"sentinelV2Ready"`
	}{Settings: a.settings(), ApiURL: a.baseURL + "/api/yggdrasil/"}
	if u == nil {
		v.SiteName = v.Settings.displayName()
		v.SkinMode = ""
		v.SkinStorage = ""
	} else {
		if !u.Can("settings.storage") && !u.Can("settings.general") && !u.Can("settings.security") {
			fail(w, 403, "forbidden")
			return
		}
		v.Stores = a.skinStores()
		v.SentinelReady = loadSentinel(sentinelV1) != nil
		v.SentinelV2Ready = loadSentinel(sentinelV2) != nil
	}
	respond(w, 200, v)
}
func (a *App) patchSettings(w http.ResponseWriter, r *http.Request, u *User) {
	var fields map[string]json.RawMessage
	if !decode(w, r, &fields) {
		return
	}
	for k := range fields {
		var p string
		switch k {
		case "siteName", "siteTitleEnabled", "registration", "allowNonEnglishNames", "allowLongNames", "renameEnabled", "renameCooldown", "nameProtection":
			p = "settings.general"
		case "captcha", "captchaLogin", "captchaRegister":
			p = "settings.security"
		case "skinEnabled", "skinCooldown", "skinDailyLimit", "skinMaxBytes", "skinRetentionDays", "skinStorage", "skinMode":
			p = "settings.storage"
		default:
			fail(w, 400, "invalid_request")
			return
		}
		if !u.Can(p) {
			fail(w, 403, "forbidden")
			return
		}
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	before := a.settings()
	next := before
	patch, _ := json.Marshal(fields)
	if json.Unmarshal(patch, &next) != nil {
		fail(w, 400, "invalid_request")
		return
	}
	if next.normalizeBrand() != nil || next.RenameCooldown < 0 || next.RenameCooldown > 31536000 || next.NameProtection < 0 || next.NameProtection > 31536000 || next.SkinCooldown < 0 || next.SkinCooldown > 31536000 || next.SkinDailyLimit < 1 || next.SkinDailyLimit > 100 || next.SkinRetentionDays < 1 || next.SkinRetentionDays > 365 || next.SkinMaxBytes < 4096 || next.SkinMaxBytes > 262144 || !slices.Contains(a.skinStores(), next.SkinStorage) || (next.SkinMode != "redirect" && next.SkinMode != "proxy") || (next.Captcha != "off" && next.Captcha != "altcha" && loadSentinel(next.Captcha) == nil) {
		fail(w, 400, "invalid_request")
		return
	}
	data, _ := json.Marshal(next)
	if _, e := a.db.ExecContext(r.Context(), "UPDATE settings SET data=? WHERE id=1", data); e != nil {
		fail(w, 503, "unavailable")
		return
	}
	a.config.Store(&next)
	a.logChange(r, u.ID, "settings.edit", "site", before, next)
	a.configView(w, r, u)
}
