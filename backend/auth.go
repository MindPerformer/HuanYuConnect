package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/argon2"
)

// Existing and imported names are bounded by our storage limit, not the
// current registration policy. Changing a switch must not lock players out.
const maxPlayerNameUnits = 32

func validExistingName(name string) bool {
	return validPlayerName(name, true, maxPlayerNameUnits)
}

func (s Settings) allowsNewName(name string) bool {
	limit := 16
	if s.AllowLongNames {
		limit = maxPlayerNameUnits
	}
	return validPlayerName(name, s.AllowNonEnglishNames, limit)
}

func validPlayerName(name string, allowNonEnglish bool, limit int) bool {
	units, count := 0, 0
	nonEnglish := false
	for _, r := range name {
		if r > unicode.MaxASCII {
			if !allowNonEnglish || !unicode.IsLetter(r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) {
				return false
			}
			nonEnglish = true
		} else if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
		count++
		units += utf16.RuneLen(r) // Java counts UTF-16 units, not bytes or code points.
		if units > limit {
			return false
		}
	}
	return count >= 3 || (nonEnglish && count == 2)
}

var denied = errors.New("invalid credentials")

func validPassword(p string) bool { n := utf8.RuneCountInString(p); return n >= 8 && n <= 128 }

// Bound aggregate Argon2 memory on small containers.
var hashing = make(chan struct{}, 4)

func derive(p string, salt []byte) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(p), salt, 3, 64*1024, 1, 32)
}

const hashPrefix = "$argon2id$v=19$m=65536,t=3,p=1$"

func hashPassword(p string) string {
	var salt [16]byte
	rand.Read(salt[:])
	enc := base64.RawStdEncoding
	return hashPrefix + enc.EncodeToString(salt[:]) + "$" + enc.EncodeToString(derive(p, salt[:]))
}
func matches(p, h string) bool {
	values, ok := strings.CutPrefix(h, hashPrefix)
	if !ok {
		return false
	}
	s, v, ok := strings.Cut(values, "$")
	if !ok {
		return false
	}
	salt, e := base64.RawStdEncoding.DecodeString(s)
	if e != nil || len(salt) != 16 {
		return false
	}
	want, e := base64.RawStdEncoding.DecodeString(v)
	return e == nil && subtle.ConstantTimeCompare(derive(p, salt), want) == 1
}

type previousNameLogin struct {
	PreviousName string    `json:"previousName"`
	ExpiresAt    time.Time `json:"expiresAt"`
}
type User struct {
	ID                         int64              `json:"id"`
	Username                   string             `json:"username"`
	UUID                       string             `json:"uuid"`
	Root                       bool               `json:"root"`
	Skin                       string             `json:"skin"`
	Model                      string             `json:"model"`
	SkinAt                     *time.Time         `json:"skinAt"`
	RenamedAt                  *time.Time         `json:"renamedAt"`
	CreatedAt                  time.Time          `json:"createdAt"`
	BannedUntil                *time.Time         `json:"bannedUntil"`
	Version                    int64              `json:"version"`
	MFA                        bool               `json:"mfa"`
	MustChange                 bool               `json:"mustChange"`
	PreviousNameLogin          *previousNameLogin `json:"previousNameLogin,omitempty"`
	Permissions                []string           `json:"permissions"`
	hash, secret, appHash, sid string
}

func (u *User) Can(p string) bool { return u.Root || slices.Contains(u.Permissions, p) }
func (u *User) active() bool      { return u.BannedUntil == nil || u.BannedUntil.Before(time.Now()) }

const userCols = `id,username,COALESCE(uuid,''),is_root,skin,model,skin_at,renamed_at,created_at,banned_until,version,must_change,password_hash,mfa_secret,app_hash`

type scanner interface{ Scan(...any) error }

func scanUser(row scanner, extra ...any) (*User, error) {
	u := &User{Permissions: []string{}}
	fields := []any{&u.ID, &u.Username, &u.UUID, &u.Root, &u.Skin, &u.Model, &u.SkinAt, &u.RenamedAt, &u.CreatedAt, &u.BannedUntil, &u.Version, &u.MustChange, &u.hash, &u.secret, &u.appHash}
	err := row.Scan(append(fields, extra...)...)
	if err != nil {
		return nil, err
	}
	u.MFA = u.secret != ""
	return u, nil
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func loadPermissions(ctx context.Context, q querier, u *User) error {
	if u.Root {
		u.Permissions = allPermissions
		return nil
	}
	rows, e := q.QueryContext(ctx, `SELECT permissions FROM grants_direct WHERE account_id=? UNION ALL SELECT g.permissions FROM access_groups g JOIN memberships m ON g.id=m.group_id WHERE m.account_id=?`, u.ID, u.ID)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		var p []string
		if e = rows.Scan(&data); e != nil {
			return e
		}
		if e = json.Unmarshal(data, &p); e != nil {
			return e
		}
		u.Permissions = append(u.Permissions, p...)
	}
	slices.Sort(u.Permissions)
	u.Permissions = slices.Compact(u.Permissions)
	return rows.Err()
}
func (a *App) userByID(ctx context.Context, id int64) (*User, error) {
	u, e := scanUser(a.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM accounts WHERE id=?", id))
	if e != nil {
		return nil, e
	}
	if !u.active() {
		return nil, denied
	}
	return u, nil
}

var otpRequired = errors.New("otp required")

func (a *App) loginUser(r *http.Request, login, password, otp string, game bool) (*User, error) {
	ctx := r.Context()
	login = strings.TrimSpace(login)
	if (!validExistingName(login) && !strings.EqualFold(login, "@root")) || password == "" || !a.allow(ctx, "login:ip:"+a.ip(r), 30, time.Minute) {
		return nil, denied
	}
	u, err := scanUser(a.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM accounts WHERE username=?", login))
	if err == sql.ErrNoRows && !game {
		// Only the latest release counts, even if an older reservation lasted longer.
		var previous previousNameLogin
		u, err = scanUser(a.db.QueryRowContext(ctx, `SELECT `+userCols+`,name,reserved_until FROM accounts
			JOIN (SELECT account_id,name,reserved_until FROM names WHERE name=? ORDER BY id DESC LIMIT 1) n
			ON n.account_id=accounts.id WHERE is_root=0 AND reserved_until>UTC_TIMESTAMP()
			AND NOT EXISTS (SELECT 1 FROM accounts WHERE username=?)`, login, login), &previous.PreviousName, &previous.ExpiresAt)
		if err == nil {
			u.PreviousNameLogin = &previous
		}
	}
	if err != nil {
		return nil, err
	}
	// Current and previous names share a single account login budget.
	if !a.allow(ctx, fmt.Sprintf("login:account:%d", u.ID), 10, time.Minute) || !u.active() || (game && (u.Root || u.MustChange || u.UUID == "")) {
		return nil, denied
	}
	if game && u.MFA {
		if u.hash == "" || u.appHash == "" || !equalString(u.appHash, digest(password)) {
			return nil, denied
		}
		return u, nil
	}
	if u.hash == "" {
		// Only fetch legacy material for this account on its first login.
		var raw []byte
		var credential LegacyCredential
		err = a.db.QueryRowContext(ctx, `SELECT legacy FROM accounts WHERE id=? AND version=? AND is_root=0`, u.ID, u.Version).Scan(&raw)
		if err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &credential) != nil || !credential.matches(password) {
			return nil, denied
		}
	} else if !matches(password, u.hash) {
		return nil, denied
	}
	if !a.otpOK(ctx, u, otp) {
		return nil, otpRequired
	}
	return u, nil
}

// A password reset, ban or competing first login must win over stale verification.
func (a *App) upgradePassword(ctx context.Context, u *User, password string) error {
	if u.hash != "" {
		return nil
	}
	hash := hashPassword(password)
	res, err := a.db.ExecContext(ctx, `UPDATE accounts SET password_hash=?,legacy=NULL,version=version+1
		WHERE id=? AND version=? AND password_hash='' AND legacy IS NOT NULL AND is_root=0`, hash, u.ID, u.Version)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return denied
	}
	u.hash = hash
	u.Version++
	return nil
}

func (a *App) gameLogin(r *http.Request, login, password string) (*User, error) {
	u, err := a.loginUser(r, login, password, "", true)
	if err == nil && !strings.HasSuffix(r.URL.Path, "/signout") {
		err = a.upgradePassword(r.Context(), u, password)
	}
	return u, err
}
func (a *App) otpOK(ctx context.Context, u *User, code string) bool {
	return !u.MFA || (totp.Validate(code, u.secret) && a.rdb.SetNX(ctx, fmt.Sprintf("otp:%d:%s", u.ID, digest(code)), 1, 90*time.Second).Val())
}

const cookieName = "hyc_session"

func (a *App) cookie(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.baseURL, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: age})
}
func (a *App) issue(w http.ResponseWriter, r *http.Request, u *User) {
	ctx := r.Context()
	raw := token()
	sid := digest(raw)
	const ttl = 7 * 24 * time.Hour
	if err := loadPermissions(ctx, a.db, u); err != nil {
		fail(w, 503, "unavailable")
		return
	}
	device := []rune(r.UserAgent())
	if len(device) > 512 {
		device = device[:512]
	}
	_, err := a.db.ExecContext(ctx, `INSERT INTO web_sessions(id,sid,account_id,version,ip,device,expires_at) VALUES(?,?,?,?,?,?,?)`, uuid.NewString(), sid, u.ID, u.Version, a.ip(r), string(device), time.Now().UTC().Add(ttl))
	if err != nil {
		fail(w, 503, "unavailable")
		return
	}
	p := a.rdb.TxPipeline()
	p.Set(ctx, "web:"+sid, u.ID, ttl)
	p.Set(ctx, "reauth:"+sid, 1, 10*time.Minute)
	if _, err = p.Exec(ctx); err != nil {
		fail(w, 503, "unavailable")
		return
	}
	a.cookie(w, raw, int(ttl.Seconds()))
	respond(w, 200, u)
}
func (a *App) session(r *http.Request) (*User, error) {
	c, e := r.Cookie(cookieName)
	if e != nil {
		return nil, e
	}
	ctx := r.Context()
	sid := digest(c.Value)
	id, e := a.rdb.Get(ctx, "web:"+sid).Int64()
	if e != nil {
		return nil, e
	}
	u, e := scanUser(a.db.QueryRowContext(ctx, "SELECT "+userCols+` FROM accounts a WHERE id=? AND EXISTS(SELECT 1 FROM web_sessions s WHERE s.sid=? AND s.account_id=a.id AND s.version=a.version AND s.expires_at>UTC_TIMESTAMP())`, id, sid))
	if e != nil || !u.active() {
		return nil, denied
	}
	u.sid = sid
	return u, loadPermissions(ctx, a.db, u)
}

type userHandler func(http.ResponseWriter, *http.Request, *User)

func (a *App) require(permission string, h userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, e := a.session(r)
		if e != nil {
			fail(w, 401, "unauthorized")
			return
		}
		if u.MustChange && r.URL.Path != "/api/v1/me/password" && r.URL.Path != "/api/v1/me" && r.URL.Path != "/api/v1/logout" {
			fail(w, 403, "change_required")
			return
		}
		if permission != "" && !u.Can(permission) {
			fail(w, 403, "forbidden")
			return
		}
		if permission != "" || strings.HasPrefix(r.URL.Path, "/api/v1/admin/") || r.URL.Query().Has("accountId") {
			if !u.MFA {
				fail(w, 403, "mfa_required")
				return
			}
			if r.Method != "GET" && a.rdb.Exists(r.Context(), "reauth:"+u.sid).Val() == 0 {
				fail(w, 403, "reauth_required")
				return
			}
		}
		h(w, r, u)
	}
}
