package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var allPermissions = strings.Fields(`overview.read players.read players.create players.edit players.password players.ban players.revoke players.cooldown
 groups.read groups.create groups.edit groups.delete groups.assign permissions.assign audit.read
 settings.general settings.security settings.storage skins.read skins.manage skins.cleanup skins.bypass migration.preview migration.execute`)

type access struct {
	Direct []string `json:"direct"`
	Groups []int64  `json:"groups"`
}
type group struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	Members     int      `json:"members"`
}

func containsAll(u *User, permissions []string) bool {
	for _, p := range permissions {
		if !slices.Contains(allPermissions, p) || !u.Can(p) {
			return false
		}
	}
	return true
}
func (a *App) canManage(r *http.Request, u *User, id int64) bool {
	target, e := a.userByID(r.Context(), id)
	if e != nil || target.Root {
		return false
	}
	return loadPermissions(r.Context(), a.db, target) == nil && containsAll(u, target.Permissions)
}
func readAccess(ctx context.Context, q querier, id int64) (access, error) {
	v := access{Direct: []string{}, Groups: []int64{}}
	var raw []byte
	e := q.QueryRowContext(ctx, "SELECT permissions FROM grants_direct WHERE account_id=?", id).Scan(&raw)
	if e == nil {
		e = json.Unmarshal(raw, &v.Direct)
	}
	if e != nil && e != sql.ErrNoRows {
		return v, e
	}
	rows, e := q.QueryContext(ctx, "SELECT group_id FROM memberships WHERE account_id=? ORDER BY group_id", id)
	if e != nil {
		return v, e
	}
	defer rows.Close()
	for rows.Next() {
		var gid int64
		if e = rows.Scan(&gid); e != nil {
			return v, e
		}
		v.Groups = append(v.Groups, gid)
	}
	return v, rows.Err()
}

// All permission mutations lock the same row before checking the actor and target.
func (a *App) adminTx(r *http.Request, u *User) (*sql.Tx, error) {
	ctx := r.Context()
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	var id int
	if e = tx.QueryRowContext(ctx, "SELECT id FROM settings WHERE id=1 FOR UPDATE").Scan(&id); e != nil {
		tx.Rollback()
		return nil, e
	}
	live, e := scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM accounts WHERE id=? FOR UPDATE", u.ID))
	if e != nil || live.Version != u.Version || !live.active() || !live.MFA || loadPermissions(ctx, tx, live) != nil {
		tx.Rollback()
		return nil, denied
	}
	u.Permissions = live.Permissions
	return tx, nil
}
func managed(ctx context.Context, tx *sql.Tx, u *User, id int64) (*User, error) {
	t, e := scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM accounts WHERE id=? FOR UPDATE", id))
	if e != nil || t.Root || id == u.ID || loadPermissions(ctx, tx, t) != nil || !containsAll(u, t.Permissions) {
		return nil, denied
	}
	return t, nil
}
func (a *App) assign(w http.ResponseWriter, r *http.Request, u *User) {
	var in access
	if !decode(w, r, &in) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ctx := r.Context()
	tx, e := a.adminTx(r, u)
	if e != nil {
		fail(w, 403, "forbidden")
		return
	}
	defer tx.Rollback()
	if _, e = managed(ctx, tx, u, id); e != nil {
		fail(w, 403, "forbidden")
		return
	}
	old, e := readAccess(ctx, tx, id)
	if e != nil {
		fail(w, 503, "unavailable")
		return
	}
	if in.Direct == nil {
		in.Direct = old.Direct
	}
	if in.Groups == nil {
		in.Groups = old.Groups
	}
	slices.Sort(in.Direct)
	in.Direct = slices.Compact(in.Direct)
	slices.Sort(in.Groups)
	in.Groups = slices.Compact(in.Groups)
	if !containsAll(u, in.Direct) || (!u.Can("permissions.assign") && !slices.Equal(in.Direct, old.Direct)) || (!u.Can("groups.assign") && !slices.Equal(in.Groups, old.Groups)) || (!u.Can("permissions.assign") && !u.Can("groups.assign")) {
		fail(w, 403, "forbidden")
		return
	}
	for _, gid := range in.Groups {
		var data []byte
		var p []string
		if tx.QueryRowContext(ctx, "SELECT permissions FROM access_groups WHERE id=?", gid).Scan(&data) != nil || json.Unmarshal(data, &p) != nil || !containsAll(u, p) {
			fail(w, 403, "forbidden")
			return
		}
	}
	raw, _ := json.Marshal(in.Direct)
	_, e = tx.ExecContext(ctx, "REPLACE INTO grants_direct(account_id,permissions) VALUES(?,?)", id, raw)
	if e == nil {
		_, e = tx.ExecContext(ctx, "DELETE FROM memberships WHERE account_id=?", id)
	}
	for _, gid := range in.Groups {
		if e != nil {
			break
		}
		_, e = tx.ExecContext(ctx, "INSERT INTO memberships(account_id,group_id) VALUES(?,?)", id, gid)
	}
	if e != nil || tx.Commit() != nil {
		fail(w, 409, "conflict")
		return
	}
	a.logChange(r, u.ID, "players.access", r.PathValue("id"), old, in)
	w.WriteHeader(204)
}
func (a *App) groups(w http.ResponseWriter, r *http.Request, u *User) {
	rows, e := a.db.QueryContext(r.Context(), "SELECT g.id,g.name,g.permissions,(SELECT COUNT(*) FROM memberships WHERE group_id=g.id) FROM access_groups g ORDER BY g.id")
	if e != nil {
		fail(w, 503, "unavailable")
		return
	}
	defer rows.Close()
	groups := []group{}
	for rows.Next() {
		var g group
		var raw []byte
		if rows.Scan(&g.ID, &g.Name, &raw, &g.Members) != nil || json.Unmarshal(raw, &g.Permissions) != nil {
			fail(w, 503, "unavailable")
			return
		}
		groups = append(groups, g)
	}
	respond(w, 200, map[string]any{"items": groups, "permissions": allPermissions})
}
func (a *App) editGroup(w http.ResponseWriter, r *http.Request, u *User) {
	var in, old group
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if r.Method != "DELETE" {
		if !decode(w, r, &in) {
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || utf8.RuneCountInString(in.Name) > 64 || in.Permissions == nil {
			fail(w, 400, "invalid_request")
			return
		}
		slices.Sort(in.Permissions)
		in.Permissions = slices.Compact(in.Permissions)
	}
	tx, e := a.adminTx(r, u)
	if e != nil {
		fail(w, 403, "forbidden")
		return
	}
	defer tx.Rollback()
	action := map[string]string{"POST": "groups.create", "DELETE": "groups.delete", "PUT": "groups.edit"}[r.Method]
	if !u.Can(action) || !containsAll(u, in.Permissions) {
		fail(w, 403, "forbidden")
		return
	}
	if r.Method != "POST" {
		var raw []byte
		if tx.QueryRowContext(ctx, "SELECT id,name,permissions FROM access_groups WHERE id=?", id).Scan(&old.ID, &old.Name, &raw) != nil || json.Unmarshal(raw, &old.Permissions) != nil || !containsAll(u, old.Permissions) {
			fail(w, 403, "forbidden")
			return
		}
	}
	data, _ := json.Marshal(in.Permissions)
	switch r.Method {
	case "POST":
		var result sql.Result
		result, e = tx.ExecContext(ctx, "INSERT INTO access_groups(name,permissions) VALUES(?,?)", in.Name, data)
		if e == nil {
			id, _ = result.LastInsertId()
		}
	case "PUT":
		_, e = tx.ExecContext(ctx, "UPDATE access_groups SET name=?,permissions=? WHERE id=?", in.Name, data, id)
	case "DELETE":
		_, e = tx.ExecContext(ctx, "DELETE FROM access_groups WHERE id=?", id)
	}
	if e != nil || tx.Commit() != nil {
		fail(w, 409, "conflict")
		return
	}
	in.ID = id
	a.logChange(r, u.ID, action, strconv.FormatInt(id, 10), old, in)
	respond(w, 200, in)
}
