package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
)

type creds struct {
	Username, Password, NewPassword, Captcha, OTP string
}

func (a *App) accountRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/v1/login", a.login)
	m.HandleFunc("POST /api/v1/register", a.register)
	for pattern, fn := range map[string]userHandler{
		"GET /api/v1/me":      func(w http.ResponseWriter, r *http.Request, u *User) { respond(w, 200, u) },
		"POST /api/v1/logout": a.logout, "GET /api/v1/me/sessions": a.sessions, "DELETE /api/v1/me/sessions/{id}": a.sessions, "DELETE /api/v1/me/sessions": a.sessions,
		"PUT /api/v1/me/name": a.changeName, "PUT /api/v1/me/password": a.changePassword, "POST /api/v1/me/reauth": a.reauth,
		"POST /api/v1/me/mfa": a.mfa, "PUT /api/v1/me/mfa": a.mfa, "DELETE /api/v1/me/mfa": a.mfa,
		"POST /api/v1/me/app-password": a.applicationPassword, "DELETE /api/v1/me/app-password": a.applicationPassword,
	} {
		m.HandleFunc(pattern, a.require("", fn))
	}
}
func (a *App) login(w http.ResponseWriter, r *http.Request) {
	var in creds
	if !decode(w, r, &in) {
		return
	}
	if !a.captchaOK(r, "login", in.Captcha) {
		fail(w, 400, "captcha_invalid")
		return
	}
	u, err := a.loginUser(r, in.Username, in.Password, in.OTP, false)
	if err == nil {
		err = a.upgradePassword(r.Context(), u, in.Password)
	}
	switch err {
	case nil:
		a.issue(w, r, u)
	case otpRequired:
		fail(w, 401, "otp_required")
	case denied, sql.ErrNoRows:
		fail(w, 401, "invalid_credentials")
	default:
		fail(w, 503, "unavailable")
	}
}
func (a *App) logout(w http.ResponseWriter, r *http.Request, u *User) {
	if _, e := a.db.ExecContext(r.Context(), "DELETE FROM web_sessions WHERE sid=?", u.sid); e != nil {
		fail(w, 503, "unavailable")
		return
	}
	a.rdb.Del(r.Context(), "web:"+u.sid, "reauth:"+u.sid)
	a.cookie(w, "", -1)
	w.WriteHeader(204)
}
func (a *App) sessions(w http.ResponseWriter, r *http.Request, u *User) {
	ctx := r.Context()
	if r.Method == "DELETE" {
		var e error
		if id := r.PathValue("id"); id != "" {
			_, e = a.db.ExecContext(ctx, "DELETE FROM web_sessions WHERE id=? AND account_id=?", id, u.ID)
		} else {
			_, e = a.db.ExecContext(ctx, "UPDATE accounts SET version=version+1 WHERE id=?", u.ID)
			a.cookie(w, "", -1)
		}
		if e != nil {
			fail(w, 503, "unavailable")
			return
		}
		w.WriteHeader(204)
		return
	}
	rows, e := a.db.QueryContext(ctx, `SELECT id,ip,device,created_at,sid=? FROM web_sessions WHERE account_id=? AND version=? AND expires_at>UTC_TIMESTAMP() ORDER BY created_at DESC`, u.sid, u.ID, u.Version)
	if e != nil {
		fail(w, 503, "unavailable")
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id, ip, device string
		var at time.Time
		var current bool
		if rows.Scan(&id, &ip, &device, &at, &current) != nil {
			fail(w, 503, "unavailable")
			return
		}
		items = append(items, map[string]any{"id": id, "ip": ip, "device": device, "createdAt": at, "current": current})
	}
	respond(w, 200, map[string]any{"items": items})
}
func (a *App) register(w http.ResponseWriter, r *http.Request) {
	if !a.settings().Registration {
		fail(w, 403, "registration_closed")
		return
	}
	var in creds
	if !decode(w, r, &in) {
		return
	}
	if !a.allow(r.Context(), "register:"+a.ip(r), 10, time.Hour) {
		fail(w, 429, "rate_limited")
		return
	}
	if !a.captchaOK(r, "register", in.Captcha) {
		fail(w, 400, "captcha_invalid")
		return
	}
	u, code := a.create(r.Context(), in, false)
	if code != "" {
		fail(w, 400, code)
		return
	}
	a.issue(w, r, u)
}
func (a *App) create(ctx context.Context, in creds, force bool) (*User, string) {
	if !playerName.MatchString(in.Username) {
		return nil, "invalid_username"
	}
	if !validPassword(in.Password) {
		return nil, "invalid_password"
	}
	id := strings.ReplaceAll(uuid.NewString(), "-", "")
	hash := hashPassword(in.Password)
	res, err := a.db.ExecContext(ctx, `INSERT INTO accounts(username,uuid,password_hash,must_change)
		SELECT ?,?,?,? FROM DUAL WHERE NOT EXISTS (SELECT 1 FROM names WHERE name=? AND reserved_until>UTC_TIMESTAMP())`, in.Username, id, hash, force, in.Username)
	if err != nil {
		return nil, writeError(err, "username_taken")
	}
	account, _ := res.LastInsertId()
	if account == 0 {
		return nil, "username_taken"
	}
	u, e := a.userByID(ctx, account)
	if e != nil {
		return nil, "unavailable"
	}
	return u, ""
}
func (a *App) rename(ctx context.Context, tx *sql.Tx, u *User, name string, bypass bool) string {
	cfg := a.settings()
	if u.Root || !playerName.MatchString(name) || u.Username == name {
		return "invalid_username"
	}
	if !bypass {
		if !cfg.RenameEnabled {
			return "rename_disabled"
		}
		if u.RenamedAt != nil && time.Since(*u.RenamedAt) < time.Duration(cfg.RenameCooldown)*time.Second {
			return "rename_cooldown"
		}
	}
	// A locking read sees reservations committed while this rename was waiting.
	var owner int64
	err := tx.QueryRowContext(ctx, `SELECT account_id FROM names WHERE name=? AND account_id<>?
		AND reserved_until>UTC_TIMESTAMP() LIMIT 1 FOR UPDATE`, name, u.ID).Scan(&owner)
	if err == nil {
		return "username_taken"
	}
	if err != sql.ErrNoRows {
		return "unavailable"
	}
	// Reclaiming a name ends its previous grace period, even if the next one is shorter.
	if _, err := tx.ExecContext(ctx, `UPDATE names SET reserved_until=UTC_TIMESTAMP()
		WHERE name=? AND account_id=? AND reserved_until>UTC_TIMESTAMP()`, name, u.ID); err != nil {
		return "unavailable"
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO names(account_id,name,reserved_until) VALUES(?,?,DATE_ADD(UTC_TIMESTAMP(),INTERVAL ? SECOND))`, u.ID, u.Username, cfg.NameProtection); e != nil {
		return "unavailable"
	}
	_, e := tx.ExecContext(ctx, `UPDATE accounts SET username=?,renamed_at=UTC_TIMESTAMP() WHERE id=?`, name, u.ID)
	return writeError(e, "username_taken")
}
func (a *App) changeName(w http.ResponseWriter, r *http.Request, u *User) {
	var in creds
	if !decode(w, r, &in) || !a.confirm(w, r, u, in, false) {
		return
	}
	ctx := r.Context()
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		fail(w, 503, "unavailable")
		return
	}
	defer tx.Rollback()
	current, e := scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM accounts WHERE id=? FOR UPDATE", u.ID))
	if e != nil || current.Version != u.Version {
		fail(w, 409, "conflict")
		return
	}
	if code := a.rename(ctx, tx, current, in.Username, false); code != "" {
		fail(w, 400, code)
		return
	}
	if tx.Commit() != nil {
		fail(w, 503, "unavailable")
		return
	}
	a.fresh(w, r, u, false)
}
func (a *App) fresh(w http.ResponseWriter, r *http.Request, u *User, reissue bool) {
	now, e := a.userByID(r.Context(), u.ID)
	if e != nil || now.Version != u.Version {
		fail(w, 401, "unauthorized")
		return
	}
	if reissue {
		a.issue(w, r, now)
		return
	}
	now.Permissions = u.Permissions
	respond(w, 200, now)
}
func (a *App) confirm(w http.ResponseWriter, r *http.Request, u *User, in creds, otp bool) bool {
	ctx := r.Context()
	if !a.allow(ctx, "verify:"+u.sid, 10, time.Minute) || !matches(in.Password, u.hash) {
		fail(w, 403, "invalid_credentials")
		return false
	}
	if otp && !a.otpOK(ctx, u, in.OTP) {
		fail(w, 403, "otp_required")
		return false
	}
	return true
}
func (a *App) reauth(w http.ResponseWriter, r *http.Request, u *User) {
	var in creds
	if !decode(w, r, &in) || !a.confirm(w, r, u, in, true) {
		return
	}
	if a.rdb.Set(r.Context(), "reauth:"+u.sid, 1, 10*time.Minute).Err() != nil {
		fail(w, 503, "unavailable")
		return
	}
	w.WriteHeader(204)
}
func (a *App) securityUpdate(ctx context.Context, u *User, fields string, value string) bool {
	res, e := a.db.ExecContext(ctx, "UPDATE accounts SET "+fields+",version=version+1,app_hash='' WHERE id=? AND version=?", value, u.ID, u.Version)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	u.Version++
	return n == 1
}
func (a *App) changePassword(w http.ResponseWriter, r *http.Request, u *User) {
	var in creds
	if !decode(w, r, &in) || !a.confirm(w, r, u, in, false) {
		return
	}
	if !validPassword(in.NewPassword) || in.NewPassword == in.Password {
		fail(w, 400, "invalid_password")
		return
	}
	if !a.securityUpdate(r.Context(), u, "password_hash=?,legacy=NULL,must_change=0", hashPassword(in.NewPassword)) {
		fail(w, 409, "conflict")
		return
	}
	a.fresh(w, r, u, true)
}
func (a *App) mfa(w http.ResponseWriter, r *http.Request, u *User) {
	var in creds
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	key := "enroll:" + u.sid
	var secret string
	switch r.Method {
	case "POST":
		if u.MFA {
			fail(w, 409, "conflict")
			return
		}
		if !a.confirm(w, r, u, in, false) {
			return
		}
		k, e := totp.Generate(totp.GenerateOpts{Issuer: a.settings().displayName(), AccountName: u.Username})
		if e != nil || a.rdb.Set(ctx, key, k.Secret(), 5*time.Minute).Err() != nil {
			fail(w, 503, "unavailable")
			return
		}
		respond(w, 200, map[string]string{"secret": k.Secret(), "uri": k.URL()})
		return
	case "PUT":
		secret = a.rdb.Get(ctx, key).Val()
		if u.MFA || secret == "" || !a.allow(ctx, key+":attempt", 8, time.Minute) || !totp.Validate(in.OTP, secret) {
			fail(w, 400, "invalid_code")
			return
		}
		a.rdb.Del(ctx, key)
	case "DELETE":
		if !u.MFA || u.Root || len(u.Permissions) > 0 {
			fail(w, 403, "forbidden")
			return
		}
		if !a.confirm(w, r, u, in, true) {
			return
		}
	}
	if !a.securityUpdate(ctx, u, "mfa_secret=?", secret) {
		fail(w, 409, "conflict")
		return
	}
	a.fresh(w, r, u, true)
}
func (a *App) applicationPassword(w http.ResponseWriter, r *http.Request, u *User) {
	if !u.MFA || u.Root {
		fail(w, 403, "forbidden")
		return
	}
	var raw, hash string
	if r.Method == "POST" {
		var in creds
		if !decode(w, r, &in) || !a.confirm(w, r, u, in, true) {
			return
		}
		raw = token()
		hash = digest(raw)
	}
	// Rotate the application password and retain only this browser session atomically.
	result, e := a.db.ExecContext(r.Context(), `UPDATE accounts a JOIN web_sessions s ON s.account_id=a.id
	 SET a.app_hash=?, a.version=?, s.version=? WHERE a.id=? AND a.version=? AND s.sid=? AND s.version=?`, hash, u.Version+1, u.Version+1, u.ID, u.Version, u.sid, u.Version)
	if e != nil {
		fail(w, 503, "unavailable")
		return
	}
	if n, _ := result.RowsAffected(); n != 2 {
		fail(w, 409, "conflict")
		return
	}
	respond(w, 200, map[string]string{"password": raw})
}
