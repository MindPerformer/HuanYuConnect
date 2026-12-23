package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

var skinHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (a *App) skinRoutes(m *http.ServeMux) error {
	if err := a.loadSkinStores(); err != nil {
		return err
	}
	m.HandleFunc("GET /textures/{hash}", a.texture)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		m.HandleFunc(method+" /api/v1/skin", a.require("", a.playerSkin))
	}
	m.HandleFunc("GET /api/v1/admin/skins", a.require("skins.read", a.listSkins))
	m.HandleFunc("GET /api/v1/admin/skins/{hash}/refs", a.require("skins.read", a.skinRefs))
	m.HandleFunc("GET /api/v1/admin/skins/{hash}/preview", a.require("skins.read", func(w http.ResponseWriter, r *http.Request, u *User) { a.serveSkin(w, r, true) }))
	m.HandleFunc("PUT /api/v1/admin/skins/{hash}/block", a.require("skins.manage", a.blockSkin))
	m.HandleFunc("POST /api/v1/admin/skins/cleanup", a.require("skins.cleanup", a.manualSkinCleanup))
	m.HandleFunc("POST /api/v1/admin/storage/test", a.require("settings.storage", a.testSkinStore))
	go a.dailySkinCleanup()
	return nil
}

func (a *App) playerSkin(w http.ResponseWriter, r *http.Request, u *User) {
	id := u.ID
	if r.URL.Query().Has("accountId") {
		target, err := strconv.ParseInt(r.URL.Query().Get("accountId"), 10, 64)
		if err != nil || target <= 0 {
			fail(w, 400, "invalid_request")
			return
		}
		if !u.Can("skins.manage") || !a.canManage(r, u, target) {
			fail(w, 403, "forbidden")
			return
		}
		id = target
	}
	cfg := a.settings()
	// Elevation is available only through the management flow, where require
	// has enforced MFA and a recent identity check for mutations.
	bypass := r.URL.Query().Has("accountId") && u.Can("skins.bypass")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !cfg.SkinEnabled && !bypass {
			fail(w, 403, "skin_disabled")
			return
		}
		if !a.allow(r.Context(), fmt.Sprintf("skin:user:%d", u.ID), 12, time.Minute) || !a.allow(r.Context(), "skin:ip:"+a.ip(r), 60, time.Minute) {
			fail(w, 429, "rate_limited")
			return
		}
		var data []byte
		model := "classic"
		if r.Method == http.MethodPut {
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(cfg.SkinMaxBytes)))
			if err != nil {
				fail(w, 413, "skin_too_large")
				return
			}
			model = r.URL.Query().Get("model")
			var code string
			data, code = normalizeSkin(raw, model)
			if code != "" {
				fail(w, 400, code)
				return
			}
		}
		if status, code := a.applySkin(r, u, id, cfg, model, data); code != "" {
			fail(w, status, code)
			return
		}
	}
	var hash, model string
	var changed sql.NullTime
	var used int
	err := a.db.QueryRowContext(r.Context(), `SELECT skin,model,skin_at,COALESCE(changes,0) FROM accounts a
		LEFT JOIN skin_usage su ON su.account_id=a.id AND changed_on=UTC_DATE() WHERE a.id=? AND a.uuid IS NOT NULL`, id).Scan(&hash, &model, &changed, &used)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "not_found")
		return
	}
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	var next *time.Time
	if !bypass {
		t := changed.Time.Add(time.Duration(cfg.SkinCooldown) * time.Second)
		now := time.Now().UTC()
		if cfg.SkinDailyLimit > 0 && used >= cfg.SkinDailyLimit {
			t = laterSkinTime(t, now.Truncate(24*time.Hour).Add(24*time.Hour))
		}
		if t.After(now) {
			next = &t
		}
	}
	url := ""
	if hash != "" {
		url = a.textureURL + "/textures/" + hash
	}
	respond(w, 200, map[string]any{"hash": hash, "model": model, "url": url, "nextChangeAt": next, "enabled": cfg.SkinEnabled || bypass, "maxBytes": cfg.SkinMaxBytes, "dailyLimit": cfg.SkinDailyLimit})
}

func laterSkinTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Serialize quota changes per account. Every attachment and detachment also
// locks the object row, the same lock held while reclaiming its physical file.
func (a *App) applySkin(r *http.Request, u *User, id int64, cfg Settings, model string, data []byte) (int, string) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 503, "unavailable"
	}
	defer tx.Rollback()
	bypass := false
	if r.URL.Query().Has("accountId") {
		// Use the same authorization lock as adminTx, but READ COMMITTED so
		// the last-reference check sees changes committed during a lock wait.
		var lock int
		if tx.QueryRowContext(ctx, "SELECT id FROM settings WHERE id=1 FOR SHARE").Scan(&lock) != nil {
			return 503, "unavailable"
		}
		actor, err := scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM accounts WHERE id=? FOR UPDATE", u.ID))
		if err != nil || !actor.MFA || !actor.active() || actor.Version != u.Version || loadPermissions(ctx, tx, actor) != nil || !actor.Can("skins.manage") {
			return 403, "forbidden"
		}
		if _, err = managed(ctx, tx, actor, id); err != nil {
			return 403, "forbidden"
		}
		bypass = actor.Can("skins.bypass")
		if !cfg.SkinEnabled && !bypass {
			return 403, "skin_disabled"
		}
	} else if id != u.ID {
		return 403, "forbidden"
	}
	var old, oldModel string
	var cooling bool
	err = tx.QueryRowContext(ctx, `SELECT skin,model,COALESCE(skin_at + INTERVAL ? SECOND > UTC_TIMESTAMP(),FALSE)
		FROM accounts WHERE id=? AND uuid IS NOT NULL FOR UPDATE`, cfg.SkinCooldown, id).Scan(&old, &oldModel, &cooling)
	if errors.Is(err, sql.ErrNoRows) {
		return 404, "not_found"
	}
	if err != nil {
		return 503, "unavailable"
	}
	if !bypass {
		if cooling {
			return 429, "skin_cooldown"
		}
		if cfg.SkinDailyLimit > 0 {
			_, err = tx.ExecContext(ctx, `INSERT INTO skin_usage(account_id,changed_on,changes) VALUES(?,UTC_DATE(),1)
				ON DUPLICATE KEY UPDATE changes=IF(changed_on=UTC_DATE(),changes+1,1),changed_on=UTC_DATE()`, id)
			if err != nil {
				return 503, "unavailable"
			}
			var used int
			if tx.QueryRowContext(ctx, "SELECT changes FROM skin_usage WHERE account_id=?", id).Scan(&used) != nil {
				return 503, "unavailable"
			}
			if used > cfg.SkinDailyLimit {
				return 429, "skin_limit"
			}
		}
	}
	hash := ""
	if data != nil {
		hash = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	// Acquire both locks in a stable order when two players swap skins.
	lockOld := func() error {
		_, err := tx.ExecContext(ctx, "UPDATE skins SET hash=hash WHERE hash=?", old)
		return err
	}
	if old != "" && old < hash && lockOld() != nil {
		return 503, "unavailable"
	}
	var store *skinStore
	if hash != "" {
		_, err = tx.ExecContext(ctx, `INSERT INTO skins(hash,storage) VALUES(?,?) ON DUPLICATE KEY UPDATE hash=hash`, hash, cfg.SkinStorage)
		if err != nil {
			return 503, "unavailable"
		}
		var storage string
		var blocked, missing bool
		if tx.QueryRowContext(ctx, "SELECT storage,blocked,stored_bytes=0 OR cleanup_failed FROM skins WHERE hash=?", hash).Scan(&storage, &blocked, &missing) != nil {
			return 503, "unavailable"
		}
		if blocked {
			return 403, "skin_blocked"
		}
		if a.skinBackends[storage] == nil {
			return 503, "skin_storage"
		}
		if missing {
			store = a.skinBackends[storage]
		}
		if _, err = tx.ExecContext(ctx, "UPDATE skins SET stored_bytes=?,unused_at=NULL,cleanup_failed=0 WHERE hash=?", len(data), hash); err != nil {
			return 503, "unavailable"
		}
	}
	if old > hash && lockOld() != nil {
		return 503, "unavailable"
	}
	if _, err = tx.ExecContext(ctx, "UPDATE accounts SET skin=?,model=?,skin_at=UTC_TIMESTAMP() WHERE id=?", hash, model, id); err != nil {
		return 503, "unavailable"
	}
	if old != "" && old != hash {
		_, err = tx.ExecContext(ctx, `UPDATE skins SET unused_at=UTC_TIMESTAMP() WHERE hash=? AND NOT EXISTS(SELECT 1 FROM accounts WHERE skin=?)`, old, old)
		if err != nil {
			return 503, "unavailable"
		}
	}
	if store != nil && store.write(ctx, hash, data) != nil {
		return 503, "skin_storage"
	}
	if tx.Commit() != nil {
		return 503, "unavailable"
	}
	action := "skin." + r.Method
	if bypass {
		action += ".bypass"
	}
	a.logChange(r, u.ID, action, strconv.FormatInt(id, 10), map[string]string{"hash": old, "model": oldModel}, map[string]string{"hash": hash, "model": model})
	return 200, ""
}
