package main

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// Use a dedicated MySQL schema (parseTime=true&multiStatements=true) and Redis DB.
func TestYggGameSession(t *testing.T) {
	dsn, redisURL := os.Getenv("HYC_YGG_TEST_DSN"), os.Getenv("HYC_YGG_TEST_REDIS_URL")
	if dsn == "" || redisURL == "" {
		t.Skip("requires isolated MySQL and Redis")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("mysql", dsn)
	check(err)
	defer db.Close()
	opts, err := redis.ParseURL(redisURL)
	check(err)
	rdb := redis.NewClient(opts)
	defer rdb.Close()
	a := &App{db: db, rdb: rdb, dataDir: t.TempDir(), baseURL: "https://login.example", textureURL: "https://skin.example"}
	check(a.migrate(t.Context()))
	check(a.loadSettings())
	mux := http.NewServeMux()
	check(a.yggRoutes(mux))
	password := token()
	id := "00" + digest(password)[:30]
	name := "小明" + id[2:29] // 29 units; the renamed profile reaches 32.
	_, err = db.Exec("INSERT INTO accounts (username,uuid,password_hash,skin,model) VALUES(?,?,?,?,'slim')", name, id, hashPassword(password), digest("test"))
	check(err)
	defer db.Exec("DELETE FROM accounts WHERE uuid=?", id)
	var access string
	call := func(path string, body any, status int, dest any) {
		t.Helper()
		method := "GET"
		var b bytes.Buffer
		if body != nil {
			method = "POST"
			check(json.NewEncoder(&b).Encode(body))
		}
		r := httptest.NewRequest(method, yggRoot+path, &b)
		if path == "/minecraftservices/player/certificates" {
			r.Header.Set("Authorization", "Bearer "+access)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || (status == 204 && w.Body.Len() != 0) {
			t.Fatalf("%s: HTTP %d, expected %d", path, w.Code, status)
		}
		if dest != nil {
			check(json.Unmarshal(w.Body.Bytes(), dest))
		}
	}
	var meta struct {
		SignaturePublickey string
		Meta               map[string]any
	}
	call("", nil, 200, &meta)
	call("/", nil, 200, nil)
	if meta.Meta["feature.username_check"] != false {
		t.Fatal("existing non-ASCII profiles must remain playable")
	}
	block, _ := pem.Decode([]byte(meta.SignaturePublickey))
	reloaded, err := loadYggKeys(a.dataDir)
	check(err)
	if block == nil || !bytes.Equal(block.Bytes, reloaded.publicDER) {
		t.Fatal("service trust root changed")
	}
	verify := func(payload []byte, sig string) {
		t.Helper()
		data, err := base64.StdEncoding.DecodeString(sig)
		check(err)
		digest := sha1.Sum(payload)
		check(rsa.VerifyPKCS1v15(&reloaded.private.PublicKey, crypto.SHA1, digest[:], data))
	}
	var login struct {
		AccessToken, ClientToken string
		SelectedProfile          yggProfile
	}
	credentials := map[string]any{"username": name, "password": password, "clientToken": "launcher", "requestUser": true}
	call("/authserver/authenticate", credentials, 200, &login)
	if login.ClientToken != "launcher" || login.SelectedProfile.ID != id {
		t.Fatal("launcher/profile binding")
	}
	old := map[string]string{"accessToken": login.AccessToken}
	call("/authserver/validate", old, 204, nil)
	call("/authserver/validate", map[string]string{"accessToken": login.AccessToken, "clientToken": "other"}, 403, nil)
	call("/authserver/refresh", map[string]any{"accessToken": login.AccessToken, "selectedProfile": login.SelectedProfile}, 400, nil)
	var found yggProfile
	call("/api/users/profiles/minecraft/"+url.PathEscape(name), nil, 200, &found)
	var bulk []yggProfile
	call("/api/profiles/minecraft", []string{name}, 200, &bulk)
	if found.ID != id || found.Name != name || len(bulk) != 1 || bulk[0].ID != id || bulk[0].Name != name {
		t.Fatal("non-ASCII profile lookup mismatch")
	}
	call("/minecraftservices/minecraft/profile/lookup/bulk/byid", []string{id}, 200, nil)
	call("/minecraftservices/publickeys", nil, 200, nil)
	// A real rename preserves the UUID but creates a web-only login alias.
	settings := a.settings()
	settings.Captcha = "off"
	settings.NameProtection = 15 * 86400
	settings.AllowNonEnglishNames = true
	settings.AllowLongNames = true
	a.config.Store(&settings)
	a.accountRoutes(mux)
	player, err := scanUser(db.QueryRow("SELECT "+userCols+" FROM accounts WHERE uuid=?", id))
	check(err)
	defer db.Exec("DELETE FROM names WHERE account_id=?", player.ID)
	defer db.Exec("DELETE FROM web_sessions WHERE account_id=?", player.ID)
	tx, err := db.Begin()
	check(err)
	defer tx.Rollback()
	if code := a.rename(t.Context(), tx, player, name+"New", true); code != "" {
		t.Fatal(code)
	}
	check(tx.Commit())
	disabled := settings
	disabled.AllowNonEnglishNames = false
	disabled.AllowLongNames = false
	a.config.Store(&disabled)
	call("/authserver/authenticate", credentials, 403, nil)
	call("/api/users/profiles/minecraft/"+url.PathEscape(name), nil, 204, nil)
	webLogin := func(username string, status int) User {
		t.Helper()
		body, err := json.Marshal(map[string]string{"username": username, "password": password})
		check(err)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/login", bytes.NewReader(body)))
		if w.Code != status || (len(w.Result().Cookies()) > 0) != (status == 200) {
			t.Fatalf("web login: HTTP %d, expected %d with matching session state", w.Code, status)
		}
		var result User
		check(json.Unmarshal(w.Body.Bytes(), &result))
		return result
	}
	web := webLogin(name, 200)
	notice := web.PreviousNameLogin
	var deadline time.Time
	check(db.QueryRow("SELECT reserved_until FROM names WHERE account_id=?", player.ID).Scan(&deadline))
	if web.UUID != id || web.Username != name+"New" || notice == nil || notice.PreviousName != name || !notice.ExpiresAt.Equal(deadline) {
		t.Fatal("web login did not return the current identity and reservation deadline")
	}
	if webLogin(name+"New", 200).PreviousNameLogin != nil {
		t.Fatal("current name triggered the previous-name notice")
	}
	_, err = db.Exec("UPDATE names SET reserved_until=UTC_TIMESTAMP() WHERE account_id=?", player.ID)
	check(err)
	webLogin(name, 401)
	call("/authserver/validate", old, 403, nil)
	call("/authserver/refresh", old, 200, &login)
	call("/authserver/validate", old, 403, nil)
	if login.SelectedProfile.Name != name+"New" || login.SelectedProfile.ID != id {
		t.Fatal("rename changed UUID or returned stale name")
	}
	access = login.AccessToken
	const session = "/sessionserver/session/minecraft/"
	var profile yggProfile
	join := map[string]string{"accessToken": access, "selectedProfile": id, "serverId": id}
	verifyPath := session + "hasJoined?username=" + url.QueryEscape(name+"New") + "&serverId=" + id
	call(session+"join", join, 204, nil)
	call(verifyPath, nil, 200, &profile)
	call(verifyPath, nil, 204, nil)
	if profile.ID != id || profile.Name != name+"New" || len(profile.Properties) == 0 {
		t.Fatal("missing profile")
	}
	prop := profile.Properties[0]
	verify([]byte(prop.Value), prop.Signature)
	var cert yggCertificate
	call("/minecraftservices/player/certificates", struct{}{}, 200, &cert)
	pub, _ := pem.Decode([]byte(cert.KeyPair.Public))
	if pub == nil {
		t.Fatal("invalid player key")
	}
	_, err = x509.ParsePKIXPublicKey(pub.Bytes)
	check(err)
	verify([]byte(strconv.FormatInt(cert.Expires.UnixMilli(), 10)+cert.KeyPair.Public), cert.Signature)
	raw, err := hex.DecodeString(id)
	check(err)
	payload := binary.BigEndian.AppendUint64(raw, uint64(cert.Expires.UnixMilli()))
	verify(append(payload, pub.Bytes...), cert.SignatureV2)
	call(session+"join", join, 204, nil)
	credentials["username"] = name + "New"
	call("/authserver/signout", credentials, 204, nil)
	call(verifyPath, nil, 204, nil)
	call("/authserver/refresh", map[string]string{"accessToken": access}, 403, nil)
}
