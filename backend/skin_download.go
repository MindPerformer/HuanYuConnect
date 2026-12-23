package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

func (a *App) texture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	a.serveSkin(w, r, false)
}

const activeSkin = `blocked=0 AND EXISTS(SELECT 1 FROM accounts WHERE skin=skins.hash AND uuid IS NOT NULL)`

func (a *App) serveSkin(w http.ResponseWriter, r *http.Request, preview bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	hash := r.PathValue("hash")
	if !skinHash.MatchString(hash) {
		fail(w, 404, "not_found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	query := "SELECT storage FROM skins WHERE hash=? AND stored_bytes>0"
	if !preview {
		query += " AND " + activeSkin
	}
	var name string
	err := a.db.QueryRowContext(ctx, query, hash).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "not_found")
		return
	}
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	store := a.skinBackends[name]
	if store == nil {
		fail(w, 503, "skin_storage")
		return
	}
	body, link, err := store.open(ctx, hash, !preview && a.settings().SkinMode == "redirect")
	if errors.Is(err, errSkinDirect) {
		fail(w, 502, "skin_direct")
		return
	}
	if err != nil {
		fail(w, 502, "skin_storage")
		return
	}
	if link != "" {
		// The upstream lookup can be slow. Re-check before issuing a new link.
		if a.db.QueryRowContext(ctx, query, hash).Scan(&name) != nil || a.skinBackends[name] != store {
			fail(w, 404, "not_found")
			return
		}
		w.Header().Set("Location", link)
		w.WriteHeader(http.StatusFound)
		return
	}
	defer body.Close()
	// A normalized 64x64 RGBA image is small. Verify the exact object before
	// sending it; a provider's HTML error page must never become a texture.
	data, err := readStoredSkin(body, hash)
	if err != nil {
		fail(w, 502, "skin_storage")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(data)
}

func readStoredSkin(body io.Reader, hash string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, 64<<10))
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != hash {
		return nil, errors.New("invalid stored texture")
	}
	return data, nil
}

func (a *App) testSkinStore(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct{ Storage, Mode string }
	if !decode(w, r, &in) {
		return
	}
	store := a.skinBackends[in.Storage]
	if store == nil || (in.Mode != "redirect" && in.Mode != "proxy") {
		fail(w, 400, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var hash string
	err := a.db.QueryRowContext(ctx, `SELECT hash FROM skins WHERE storage=? AND stored_bytes>0 AND `+activeSkin+` LIMIT 1`, in.Storage).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		if store.check(ctx) != nil {
			fail(w, 502, "skin_storage")
			return
		}
		respond(w, 200, map[string]any{"sample": false, "redirect": false, "url": "", "crossIP": false})
		return
	}
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	body, link, err := store.open(ctx, hash, in.Mode == "redirect")
	if link != "" {
		body, err = store.openSkinLink(ctx, link)
	}
	if err != nil {
		fail(w, 502, "skin_direct")
		return
	}
	defer body.Close()
	if _, err = readStoredSkin(body, hash); err != nil {
		fail(w, 502, "skin_storage")
		return
	}
	// The browser, not this server, must verify anonymous access from a
	// different network and the provider's actual CORS response.
	if link != "" {
		var current bool
		err = a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM skins WHERE hash=? AND storage=? AND `+activeSkin+`)`, hash, in.Storage).Scan(&current)
		if err != nil || !current {
			fail(w, 404, "not_found")
			return
		}
	}
	result := map[string]any{"sample": true, "redirect": link != "", "url": link, "crossIP": false}
	if link != "" && store.publicLinksOnly() {
		result["publicOnly"] = true
	}
	respond(w, 200, result)
}
