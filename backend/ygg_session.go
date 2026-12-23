package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type yggSession struct {
	Account int64
	Version int64
	UUID    string
	Name    string
	Client  string
}

func yggTokenKey(access string) string {
	// Do not store bearer tokens in Redis keys, indexes or join tickets.
	return "ygg:token:" + digest(access)
}

// Do not prompt launchers for a new password on a transient storage outage.
func yggSessionFailure(w http.ResponseWriter, err error) bool {
	if err == nil || errors.Is(err, redis.Nil) || errors.Is(err, denied) || errors.Is(err, sql.ErrNoRows) {
		return false
	}
	yggInternal(w)
	return true
}

func (y *yggServer) session(ctx context.Context, key string, client *string, refresh bool) (*User, string, error) {
	value, err := y.rdb.Get(ctx, key).Bytes()
	if err != nil {
		return nil, "", err
	}
	var s yggSession
	if err := json.Unmarshal(value, &s); err != nil {
		return nil, "", err
	}
	if client != nil && *client != s.Client {
		return nil, "", redis.Nil
	}
	u, err := y.userByID(ctx, s.Account)
	if err != nil {
		return nil, "", err
	}
	// A rename invalidates play, but the launcher can refresh for the current
	// name. Password changes, bans and administrative revocation invalidate both.
	if u.Root || u.MustChange || u.hash == "" || u.Version != s.Version || u.UUID != s.UUID || (!refresh && u.Username != s.Name) {
		return nil, "", redis.Nil
	}
	return u, s.Client, nil
}

func yggUserIndex(u *User) string { return fmt.Sprintf("ygg:active:%d", u.ID) }

// Rotation, expiry and the per-user limit share one atomic operation. The
// index is newest-first; an explicitly invalidated token can remain in it
// until the next rotation or expiry, but can never be used again.
var yggIssue = redis.NewScript(`
local index, key, old = KEYS[1], KEYS[2], KEYS[3]
if old ~= '' and redis.call('EXISTS', old) == 0 then return 0 end
redis.call('SET', key, ARGV[1], 'EX', ARGV[2])
if old ~= '' then
  redis.call('DEL', old)
  redis.call('LREM', index, 1, old)
end
if redis.call('LPUSH', index, key) > 10 then
  redis.call('DEL', redis.call('RPOP', index))
end
redis.call('EXPIRE', index, ARGV[2])
return 1`)

var yggSignout = redis.NewScript(`
for _, key in ipairs(redis.call('LRANGE', KEYS[1], 0, -1)) do redis.call('DEL', key) end
return redis.call('DEL', KEYS[1])`)

func (y *yggServer) issue(w http.ResponseWriter, r *http.Request, u *User, client, old string, requestUser bool) {
	access := token()
	data, err := json.Marshal(yggSession{u.ID, u.Version, u.UUID, u.Username, client})
	if err != nil {
		yggInternal(w)
		return
	}
	keys := []string{yggUserIndex(u), yggTokenKey(access), old}
	ok, err := yggIssue.Run(r.Context(), y.rdb, keys, data, 15*24*3600).Int()
	if err != nil {
		yggInternal(w)
		return
	}
	if ok != 1 {
		yggInvalid(w)
		return
	}
	profile := yggProfile{ID: u.UUID, Name: u.Username}
	result := map[string]any{"accessToken": access, "clientToken": client, "selectedProfile": profile}
	if old == "" {
		result["availableProfiles"] = []yggProfile{profile}
	}
	if requestUser {
		// Expose a stable account UUID distinct from the game's permanent UUID.
		id := uuid.NewSHA1(uuid.NameSpaceURL, fmt.Appendf(nil, "%s/account/%d", y.baseURL, u.ID))
		result["user"] = map[string]any{"id": hex.EncodeToString(id[:]), "properties": []yggProperty{}}
	}
	respond(w, 200, result)
}

func (y *yggServer) authenticate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string  `json:"username"`
		Password string  `json:"password"`
		Client   *string `json:"clientToken"`
		User     bool    `json:"requestUser"`
	}
	if !yggDecode(w, r, &req) {
		return
	}
	u, err := y.gameLogin(r, req.Username, req.Password)
	if yggSessionFailure(w, err) {
		return
	}
	if err != nil {
		yggError(w, 403, "ForbiddenOperationException", "Invalid credentials. Invalid username or password.")
		return
	}
	if strings.HasSuffix(r.URL.Path, "/signout") {
		if err := yggSignout.Run(r.Context(), y.rdb, []string{yggUserIndex(u)}).Err(); err != nil {
			yggInternal(w)
			return
		}
		w.WriteHeader(204)
		return
	}
	client := ""
	if req.Client != nil {
		client = *req.Client
	} else {
		id := uuid.New()
		client = hex.EncodeToString(id[:])
	}
	y.issue(w, r, u, client, "", req.User)
}

func (y *yggServer) useToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Access   string      `json:"accessToken"`
		Client   *string     `json:"clientToken"`
		User     bool        `json:"requestUser"`
		Selected *yggProfile `json:"selectedProfile"`
	}
	if !yggDecode(w, r, &req) {
		return
	}
	key := yggTokenKey(req.Access)
	if strings.HasSuffix(r.URL.Path, "/invalidate") {
		// The invalidate endpoint deliberately ignores clientToken and is idempotent.
		if err := y.rdb.Del(r.Context(), key).Err(); err != nil {
			yggInternal(w)
			return
		}
		w.WriteHeader(204)
		return
	}
	refresh := strings.HasSuffix(r.URL.Path, "/refresh")
	u, client, err := y.session(r.Context(), key, req.Client, refresh)
	if yggSessionFailure(w, err) {
		return
	}
	if err != nil {
		yggInvalid(w)
		return
	}
	if !refresh {
		w.WriteHeader(204)
		return
	}
	if req.Selected != nil {
		// All accounts here have a single, already-bound profile.
		yggError(w, 400, "IllegalArgumentException", "Access token already has a profile assigned.")
		return
	}
	y.issue(w, r, u, client, key, req.User)
}

type yggTicket struct {
	Session string
	IP      string
}

func (y *yggServer) join(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Access  string `json:"accessToken"`
		Profile string `json:"selectedProfile"`
		Server  string `json:"serverId"`
	}
	if !yggDecode(w, r, &req) {
		return
	}
	key := yggTokenKey(req.Access)
	u, _, err := y.session(r.Context(), key, nil, false)
	if yggSessionFailure(w, err) {
		return
	}
	if err != nil || req.Server == "" || len(req.Server) > 256 || yggUUID(req.Profile) != u.UUID {
		yggInvalid(w)
		return
	}
	ticket, err := json.Marshal(yggTicket{key, y.ip(r)})
	if err != nil || y.rdb.Set(r.Context(), "ygg:join:"+req.Server, ticket, 30*time.Second).Err() != nil {
		yggInternal(w)
		return
	}
	w.WriteHeader(204)
}

func (y *yggServer) hasJoined(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	server := q.Get("serverId")
	if server == "" || len(server) > 256 || q.Get("username") == "" {
		w.WriteHeader(204)
		return
	}
	data, err := y.rdb.GetDel(r.Context(), "ygg:join:"+server).Bytes()
	if errors.Is(err, redis.Nil) {
		w.WriteHeader(204)
		return
	}
	if err != nil {
		yggInternal(w)
		return
	}
	var ticket yggTicket
	if json.Unmarshal(data, &ticket) != nil {
		yggInternal(w)
		return
	}
	if q.Has("ip") {
		ip, err := netip.ParseAddr(q.Get("ip"))
		stored, parseErr := netip.ParseAddr(ticket.IP)
		if err != nil || parseErr != nil || ip.Unmap() != stored.Unmap() {
			w.WriteHeader(204)
			return
		}
	}
	// Recheck the actual session at redemption, not just at join time.
	u, _, err := y.session(r.Context(), ticket.Session, nil, false)
	if yggSessionFailure(w, err) {
		return
	}
	if err != nil || u.Username != q.Get("username") {
		w.WriteHeader(204)
		return
	}
	y.writeProfile(w, u, true)
}
