package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// Public synthetic vectors from AuthMeReloaded 6.1.0's crypts tests.
func TestAuthMeFormats(t *testing.T) {
	for _, c := range []LegacyCredential{
		{"SHA256", "$SHA$11aa0706173d7272$dbba96681c2ae4e0bfdf226d70fbbc5e4ee3d8071faa613bc533fe8a64817d10", ""},
		{"ARGON2", "$argon2i$v=19$m=65536,t=2,p=1$dOP8NiXsPTcMgzI4Z8Rbew$ShdowtoTEWTL5UTFz1UgQOigb9JOlm4ZxWPA6WbIeUw", ""},
		{"BCRYPT", "$2a$10$6iATmYgwJVc3YONhVcZFve3Cfb5GnwvKhJ20r.hMjmcNkIT9.Uh9K", ""},
		{"BCRYPT2Y", "$2y$10$da641e404b982edf1c7c0uTU9BcKzfA2vWKV05q6r.dCvm/93wqVK", ""},
		{"PBKDF2", "pbkdf2_sha256$10000$b25801311edf$093E38B16DFF13FCE5CD64D5D888EE6E0376A3E572FE5DA6749515EA0F384413223A21C464B0BE899E64084D1FFEFD44F2AC768453C87F41B42CC6954C416900", ""},
		{"PBKDF2BASE64", "pbkdf2$4128$JddgMm9rNhbYNfEmf4pOKA==$9Q7QyaEDhqAj8KfF7FdPRq6f9uAWhMwioKvzAWMxSu8=", ""},
		{"PBKDF2DJANGO", "pbkdf2_sha256$15000$50a7ff2d7e00$t7Qx2CfzMhGEbyCa3Wk5nJvNjj3N+FdxhpwJDerl4Fs=", ""},
		{"SALTEDSHA512", "dea7a37cecf5384ae8e347fd1411efb51364b6ba1b328695de3b354612c1d7010807e8b7051c40f740e498490e1f133e2c2408327d13fbdd68e1b1f6d548e624", "29f8a3c52147f987fee7ba3e0fb311bd"},
	} {
		if !c.matches("password") || c.matches("wrong") {
			t.Errorf("%s: incompatible with AuthMe", c.Algorithm)
		}
	}
}

func TestAuthMeFirstLogin(t *testing.T) {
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
	a.config.Store(&Settings{Captcha: "off"})
	mux := http.NewServeMux()
	a.accountRoutes(mux)
	check(a.yggRoutes(mux))
	const web = "/api/v1/login"
	const game = yggRoot + "/authserver/authenticate"
	for _, first := range []string{web, game} {
		id := digest(token())[:32]
		name := "Old" + id[:9]
		const password = "旧pass"
		legacy, err := json.Marshal(LegacyCredential{"SHA256", "$SHA$abc123$" + digest(digest(password)+"abc123"), ""})
		check(err)
		result, err := db.Exec(`INSERT INTO accounts(username,uuid,password_hash,legacy) VALUES(?,?,'',?)`, name, id, string(legacy))
		check(err)
		uid, err := result.LastInsertId()
		check(err)
		defer db.Exec("DELETE FROM accounts WHERE id=?", uid)
		defer db.Exec("DELETE FROM web_sessions WHERE account_id=?", uid)
		login := func(path, p string, status int) {
			t.Helper()
			body, err := json.Marshal(map[string]string{"username": name, "password": p})
			check(err)
			r := httptest.NewRequest("POST", path, bytes.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != status || strings.Contains(w.Body.String(), "$SHA$") || (status == 200 && !strings.Contains(w.Body.String(), id)) {
				t.Fatalf("%s response: HTTP %d, expected %d and original UUID on success", path, w.Code, status)
			}
		}
		state := func(upgraded bool) string {
			t.Helper()
			var hash string
			var cleared bool
			var version int
			check(db.QueryRow(`SELECT password_hash,legacy IS NULL,version FROM accounts WHERE id=?`, uid).Scan(&hash, &cleared, &version))
			if cleared != upgraded || (upgraded && (version != 2 || !matches(password, hash))) || (!upgraded && (version != 1 || hash != "")) {
				t.Fatalf("incorrect upgrade state after %s", first)
			}
			return hash
		}
		login(web, "wrong", 401)
		login(game, "wrong", 403)
		_, err = db.Exec(`UPDATE accounts SET mfa_secret='SYNTHETIC' WHERE id=?`, uid)
		check(err)
		login(web, password, 401)
		login(game, password, 403)
		state(false)
		_, err = db.Exec(`UPDATE accounts SET mfa_secret='' WHERE id=?`, uid)
		check(err)
		login(yggRoot+"/authserver/signout", password, 204)
		state(false)
		login(first, password, 200)
		hash := state(true)
		login(web, password, 200)
		login(game, password, 200)
		if state(true) != hash {
			t.Fatal("repeat login rewrote password")
		}
	}
}
