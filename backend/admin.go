package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-sql-driver/mysql"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func writeError(err error, duplicate string) string {
	if err == nil {
		return ""
	}
	var e *mysql.MySQLError
	if errors.As(err, &e) && e.Number == 1062 {
		return duplicate
	}
	return "unavailable"
}
func (a *App) adminRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/config", func(w http.ResponseWriter, r *http.Request) { a.configView(w, r, nil) })
	for _, route := range []struct {
		pattern, permission string
		fn                  userHandler
	}{
		{"GET /stats", "overview.read", a.stats}, {"GET /players", "players.read", a.players}, {"POST /players", "players.create", a.addPlayer}, {"GET /players/{id}", "players.read", a.player}, {"PATCH /players/{id}", "", a.updatePlayer}, {"PUT /players/{id}/access", "", a.assign},
		{"GET /groups", "groups.read", a.groups}, {"POST /groups", "groups.create", a.editGroup}, {"PUT /groups/{id}", "groups.edit", a.editGroup}, {"DELETE /groups/{id}", "groups.delete", a.editGroup},
		{"GET /settings", "", a.configView}, {"PATCH /settings", "", a.patchSettings}, {"GET /audit", "audit.read", a.auditList},
	} {
		method, path, _ := strings.Cut(route.pattern, " ")
		m.HandleFunc(method+" /api/v1/admin"+path, a.require(route.permission, route.fn))
	}
}
func (a *App) audit(r *http.Request, actor int64, action, target string) {
	a.logChange(r, actor, action, target, nil, nil)
}
func (a *App) logChange(r *http.Request, actor int64, action, target string, before, after any) {
	var detail string
	if before != nil || after != nil {
		v, _ := json.Marshal(map[string]any{"before": before, "after": after})
		detail = string(v)
	}
	if _, e := a.db.Exec("INSERT INTO audit(actor,action,target,ip,detail) VALUES(?,?,?,?,?)", actor, action, target, a.ip(r), detail); e != nil {
		log.Printf("audit write failed: %v", e)
	}
}
func page(r *http.Request) (int, int) {
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("limit"))
	if n <= 0 || n > 100 {
		n = 30
	}
	off, _ := strconv.Atoi(q.Get("offset"))
	return n, max(0, off)
}
func (a *App) auditList(w http.ResponseWriter, r *http.Request, u *User) {
	n, offset := page(r)
	var total int
	if a.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM audit").Scan(&total) != nil {
		fail(w, 503, "unavailable")
		return
	}
	rows, e := a.db.QueryContext(r.Context(), `SELECT l.id,a.username,l.action,l.target,l.ip,l.created_at,l.detail FROM audit l JOIN accounts a ON a.id=l.actor ORDER BY l.id DESC LIMIT ? OFFSET ?`, n, offset)
	if e != nil {
		fail(w, 503, "unavailable")
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id int64
		var actor, action, target, ip, detail string
		var at time.Time
		if rows.Scan(&id, &actor, &action, &target, &ip, &at, &detail) != nil {
			fail(w, 503, "unavailable")
			return
		}
		items = append(items, map[string]any{"id": id, "actor": actor, "action": action, "target": target, "ip": ip, "createdAt": at, "detail": detail})
	}
	respond(w, 200, map[string]any{"items": items, "total": total})
}
func (a *App) stats(w http.ResponseWriter, r *http.Request, u *User) {
	var players, banned, skins, groups int
	err := a.db.QueryRowContext(r.Context(), `SELECT COUNT(*),COUNT(IF(banned_until>UTC_TIMESTAMP(),1,NULL)),(SELECT COUNT(*) FROM skins),(SELECT COUNT(*) FROM access_groups) FROM accounts WHERE is_root=0`).Scan(&players, &banned, &skins, &groups)
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	respond(w, 200, map[string]int{"players": players, "banned": banned, "skins": skins, "groups": groups})
}
func (a *App) players(w http.ResponseWriter, r *http.Request, u *User) {
	n, offset := page(r)
	var total int
	where := " FROM accounts WHERE is_root=0"
	var args []any
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		where += " AND (username LIKE ? OR uuid=?)"
		args = append(args, "%"+q+"%", strings.ReplaceAll(q, "-", ""))
	}
	if g := r.URL.Query().Get("group"); g != "" {
		where += " AND EXISTS(SELECT 1 FROM memberships WHERE account_id=accounts.id AND group_id=?)"
		args = append(args, g)
	}
	ctx := r.Context()
	if a.db.QueryRowContext(ctx, "SELECT COUNT(*)"+where, args...).Scan(&total) != nil {
		fail(w, 503, "unavailable")
		return
	}
	rows, e := a.db.QueryContext(ctx, "SELECT "+userCols+where+" ORDER BY id DESC LIMIT ? OFFSET ?", append(args, n, offset)...)
	if e != nil {
		fail(w, 503, "unavailable")
		return
	}
	defer rows.Close()
	items := []*User{}
	for rows.Next() {
		p, e := scanUser(rows)
		if e != nil {
			fail(w, 503, "unavailable")
			return
		}
		items = append(items, p)
	}
	respond(w, 200, map[string]any{"items": items, "total": total})
}
func (a *App) player(w http.ResponseWriter, r *http.Request, u *User) {
	ctx := r.Context()
	p, e := scanUser(a.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM accounts WHERE is_root=0 AND id=?", r.PathValue("id")))
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	v, e := readAccess(ctx, a.db, p.ID)
	if e != nil || loadPermissions(ctx, a.db, p) != nil {
		fail(w, 503, "unavailable")
		return
	}
	rows, e := a.db.QueryContext(ctx, "SELECT name,changed_at FROM names WHERE account_id=? ORDER BY id DESC", p.ID)
	if e != nil {
		fail(w, 503, "unavailable")
		return
	}
	defer rows.Close()
	history := []any{}
	for rows.Next() {
		var name string
		var at time.Time
		if rows.Scan(&name, &at) != nil {
			fail(w, 503, "unavailable")
			return
		}
		history = append(history, map[string]any{"name": name, "changedAt": at})
	}
	respond(w, 200, struct {
		*User
		access
		History []any `json:"history"`
	}{p, v, history})
}
func (a *App) addPlayer(w http.ResponseWriter, r *http.Request, u *User) {
	var in creds
	if !decode(w, r, &in) {
		return
	}
	p, code := a.create(r.Context(), in, true)
	if code != "" {
		fail(w, 400, code)
		return
	}
	a.audit(r, u.ID, "players.create", fmt.Sprint(p.ID))
	respond(w, 201, p)
}
func (a *App) updatePlayer(w http.ResponseWriter, r *http.Request, u *User) {
	var body map[string]json.RawMessage
	if !decode(w, r, &body) {
		return
	}
	if len(body) != 1 {
		fail(w, 400, "invalid_request")
		return
	}
	var field string
	var raw json.RawMessage
	for field, raw = range body {
	}
	perm := map[string]string{"username": "players.edit", "password": "players.password", "resetCooldown": "players.cooldown", "revoke": "players.revoke", "bannedUntil": "players.ban"}[field]
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	tx, e := a.adminTx(r, u)
	if e != nil {
		fail(w, 403, "forbidden")
		return
	}
	defer tx.Rollback()
	p, e := managed(ctx, tx, u, id)
	if perm == "" || !u.Can(perm) || e != nil {
		fail(w, 403, "forbidden")
		return
	}
	var before, after any
	var val string
	var yes bool
	switch field {
	case "username":
		if json.Unmarshal(raw, &val) != nil {
			fail(w, 400, "invalid_username")
			return
		}
		if code := a.rename(ctx, tx, p, val, true); code != "" {
			fail(w, 400, code)
			return
		}
		before = p.Username
		after = val
	case "password":
		if json.Unmarshal(raw, &val) != nil || !validPassword(val) {
			fail(w, 400, "invalid_password")
			return
		}
		_, e = tx.ExecContext(ctx, "UPDATE accounts SET password_hash=?,legacy=NULL,must_change=1,app_hash='',version=version+1 WHERE id=?", hashPassword(val), id)
		after = "change_required"
	case "bannedUntil":
		var until *time.Time
		if json.Unmarshal(raw, &until) != nil || (until != nil && (until.Before(time.Now()) || until.Year() > 9999)) {
			fail(w, 400, "invalid_request")
			return
		}
		_, e = tx.ExecContext(ctx, "UPDATE accounts SET banned_until=?,app_hash='',version=version+1 WHERE id=?", until, id)
		before = p.BannedUntil
		after = until
	case "resetCooldown", "revoke":
		if json.Unmarshal(raw, &yes) != nil || !yes {
			fail(w, 400, "invalid_request")
			return
		}
		if field == "revoke" {
			_, e = tx.ExecContext(ctx, "UPDATE accounts SET version=version+1,app_hash='' WHERE id=?", id)
		} else {
			_, e = tx.ExecContext(ctx, "UPDATE accounts SET renamed_at=NULL,skin_at=NULL WHERE id=?", id)
		}
	}
	if e != nil || tx.Commit() != nil {
		fail(w, 409, "conflict")
		return
	}
	a.logChange(r, u.ID, "players."+field, r.PathValue("id"), before, after)
	w.WriteHeader(204)
}
