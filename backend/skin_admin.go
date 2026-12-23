package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var skinPrefix = regexp.MustCompile(`^[0-9a-f]{0,64}$`)

func (a *App) listSkins(w http.ResponseWriter, r *http.Request, u *User) {
	q := r.URL.Query()
	prefix := strings.ToLower(q.Get("q"))
	if !skinPrefix.MatchString(prefix) {
		fail(w, 400, "invalid_request")
		return
	}
	limit, offset := page(r)
	var total int
	err := a.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM skins WHERE hash LIKE ?", prefix+"%").Scan(&total)
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT hash,stored_bytes,storage,blocked,unused_at,cleanup_failed,
		(SELECT COUNT(*) FROM accounts WHERE skin=skins.hash) FROM skins WHERE hash LIKE ?
		ORDER BY created_at DESC,hash LIMIT ? OFFSET ?`, prefix+"%", limit, max(offset, 0))
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var hash, storage string
		var size, refs int
		var blocked, failed bool
		var unused *time.Time
		if rows.Scan(&hash, &size, &storage, &blocked, &unused, &failed, &refs) != nil {
			fail(w, 503, "unavailable")
			return
		}
		url := ""
		if size > 0 {
			url = "/api/v1/admin/skins/" + hash + "/preview"
		}
		items = append(items, map[string]any{"hash": hash, "url": url, "storage": storage, "bytes": size, "blocked": blocked, "refs": refs, "unusedAt": unused, "error": failed})
	}
	if rows.Err() != nil {
		fail(w, 503, "unavailable")
		return
	}
	respond(w, 200, map[string]any{"items": items, "total": total})
}

func (a *App) skinRefs(w http.ResponseWriter, r *http.Request, u *User) {
	hash := r.PathValue("hash")
	if !skinHash.MatchString(hash) {
		fail(w, 404, "not_found")
		return
	}
	rows, err := a.db.QueryContext(r.Context(), "SELECT id,username FROM accounts WHERE skin=? ORDER BY id", hash)
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id int64
		var name string
		if rows.Scan(&id, &name) != nil {
			fail(w, 503, "unavailable")
			return
		}
		items = append(items, map[string]any{"accountId": id, "name": name})
	}
	if rows.Err() != nil {
		fail(w, 503, "unavailable")
		return
	}
	respond(w, 200, map[string]any{"items": items})
}

func (a *App) blockSkin(w http.ResponseWriter, r *http.Request, u *User) {
	hash := r.PathValue("hash")
	var in struct{ Blocked *bool }
	if !decode(w, r, &in) {
		return
	}
	if in.Blocked == nil || !skinHash.MatchString(hash) {
		fail(w, 400, "invalid_request")
		return
	}
	ctx := r.Context()
	tx, err := a.adminTx(r, u)
	if err != nil {
		fail(w, 403, "forbidden")
		return
	}
	defer tx.Rollback()
	if !u.Can("skins.manage") {
		fail(w, 403, "forbidden")
		return
	}
	var size int
	var wasBlocked bool
	err = tx.QueryRowContext(ctx, "SELECT stored_bytes,blocked FROM skins WHERE hash=? FOR UPDATE", hash).Scan(&size, &wasBlocked)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "not_found")
		return
	}
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	if *in.Blocked {
		_, err = tx.ExecContext(ctx, `UPDATE accounts SET skin='',model='classic' WHERE skin=?`, hash)
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE skins SET blocked=1,unused_at=COALESCE(unused_at,UTC_TIMESTAMP()) WHERE hash=?`, hash)
		}
	} else if size == 0 {
		_, err = tx.ExecContext(ctx, "DELETE FROM skins WHERE hash=?", hash)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE skins SET blocked=0 WHERE hash=?", hash)
	}
	if err != nil || tx.Commit() != nil {
		fail(w, 503, "unavailable")
		return
	}
	a.logChange(r, u.ID, "skin.block", hash, wasBlocked, *in.Blocked)
	respond(w, 200, map[string]bool{"blocked": *in.Blocked})
}

func (a *App) manualSkinCleanup(w http.ResponseWriter, r *http.Request, u *User) {
	deleted, failed, err := a.cleanupSkins(r.Context())
	a.audit(r, u.ID, "skin.cleanup", fmt.Sprintf("deleted=%d failed=%d", deleted, failed))
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	respond(w, 200, map[string]int{"deleted": deleted, "failed": failed})
}

func (a *App) dailySkinCleanup() {
	for {
		_, failed, err := a.cleanupSkins(context.Background())
		if err != nil || failed > 0 {
			log.Printf("skin cleanup incomplete: failed=%d database_error=%t", failed, err != nil)
		}
		time.Sleep(24 * time.Hour)
	}
}

func (a *App) cleanupSkins(ctx context.Context) (int, int, error) {
	cutoff := time.Now().UTC().AddDate(0, 0, -a.settings().SkinRetentionDays)
	deleted, failed := 0, 0
	cursor := ""
	for {
		rows, err := a.db.QueryContext(ctx, `SELECT hash FROM skins WHERE stored_bytes>0 AND unused_at<=? AND hash>? ORDER BY hash LIMIT 100`, cutoff, cursor)
		if err != nil {
			return deleted, failed, err
		}
		var batch []string
		for rows.Next() {
			if err = rows.Scan(&cursor); err != nil {
				rows.Close()
				return deleted, failed, err
			}
			batch = append(batch, cursor)
		}
		rows.Close()
		if err = rows.Err(); err != nil || len(batch) == 0 {
			return deleted, failed, err
		}
		for _, hash := range batch {
			removed, err := a.reclaimSkin(ctx, hash, cutoff)
			if err != nil {
				failed++
			} else if removed {
				deleted++
			}
		}
	}
}

func (a *App) reclaimSkin(parent context.Context, hash string, cutoff time.Time) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	// Mark before touching external storage. Even a crash after DELETE but
	// before commit forces the next attachment to restore the physical file.
	_, err := a.db.ExecContext(ctx, `UPDATE skins SET cleanup_failed=1 WHERE hash=? AND stored_bytes>0 AND unused_at<=?`, hash, cutoff)
	if err != nil {
		return false, err
	}
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var storage string
	var blocked bool
	err = tx.QueryRowContext(ctx, `SELECT storage,blocked FROM skins WHERE hash=? AND cleanup_failed=1 AND stored_bytes>0 AND unused_at<=? FOR UPDATE`, hash, cutoff).Scan(&storage, &blocked)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var referenced bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE skin=?)", hash).Scan(&referenced)
	if err != nil {
		return false, err
	}
	if referenced {
		_, err = tx.ExecContext(ctx, "UPDATE skins SET unused_at=NULL,cleanup_failed=0 WHERE hash=?", hash)
		if err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	store := a.skinBackends[storage]
	if store == nil {
		return false, errors.New("missing skin store")
	}
	if err = store.write(ctx, hash, nil); err != nil {
		return false, err
	}
	if blocked {
		_, err = tx.ExecContext(ctx, "UPDATE skins SET stored_bytes=0,cleanup_failed=0 WHERE hash=?", hash)
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM skins WHERE hash=?", hash)
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
