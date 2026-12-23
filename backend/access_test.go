package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
)

// Run only against disposable MySQL and Redis databases.
func TestDelegatedAccess(t *testing.T) {
	dsn, endpoint := os.Getenv("HYC_ACCESS_TEST_DSN"), os.Getenv("HYC_ACCESS_TEST_REDIS_URL")
	if dsn == "" || endpoint == "" {
		t.Skip("isolated database not configured")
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
	opt, err := redis.ParseURL(endpoint)
	check(err)
	a := &App{db: db, rdb: redis.NewClient(opt)}
	defer a.rdb.Close()
	check(a.migrate(t.Context()))
	a.config.Store(&Settings{Captcha: "off", SiteName: "HuanYu"})
	m := http.NewServeMux()
	a.accountRoutes(m)
	a.adminRoutes(m)
	password := token()
	actor, code := a.create(t.Context(), creds{Username: "Ops" + digest(password)[:8], Password: password}, false)
	if code != "" {
		t.Fatal(code)
	}
	target, code := a.create(t.Context(), creds{Username: "Usr" + digest(password)[:8], Password: token()}, false)
	if code != "" {
		t.Fatal(code)
	}
	defer db.Exec("DELETE FROM accounts WHERE id IN (?,?)", actor.ID, target.ID)
	defer db.Exec("DELETE FROM grants_direct WHERE account_id IN (?,?)", actor.ID, target.ID)
	defer db.Exec("DELETE FROM web_sessions WHERE account_id=?", actor.ID)
	defer db.Exec("DELETE FROM audit WHERE actor=?", actor.ID)
	_, err = db.Exec(`INSERT INTO grants_direct VALUES(?,JSON_ARRAY('groups.create','groups.assign','players.read'))`, actor.ID)
	check(err)
	var cookie *http.Cookie
	call := func(method, path string, body any, status int, out any) {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "/api/v1/"+path, bytes.NewReader(data))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d, want %d", path, w.Code, status)
		}
		if c := w.Result().Cookies(); len(c) > 0 {
			cookie = c[0]
		}
		if out != nil {
			check(json.Unmarshal(w.Body.Bytes(), out))
		}
	}
	in := creds{Username: actor.Username, Password: password}
	call("POST", "login", in, 200, nil)
	var grant group
	grant.Name = actor.Username
	grant.Permissions = []string{"players.read"}
	call("POST", "admin/groups", grant, 403, nil)
	var key struct{ Secret string }
	call("POST", "me/mfa", in, 200, &key)
	in.OTP, err = totp.GenerateCode(key.Secret, time.Now())
	check(err)
	call("PUT", "me/mfa", in, 200, nil)
	call("POST", "admin/groups", group{Name: grant.Name, Permissions: []string{"players.password"}}, 403, nil)
	call("POST", "admin/groups", grant, 200, &grant)
	defer db.Exec("DELETE FROM access_groups WHERE id=?", grant.ID)
	path := fmt.Sprintf("admin/players/%d/access", target.ID)
	call("PUT", path, access{Direct: []string{"players.read"}}, 403, nil)
	call("PUT", path, access{Groups: []int64{grant.ID}}, 204, nil)
	call("DELETE", "me/app-password", nil, 200, nil)
	call("GET", "me", nil, 200, nil)
	_, err = db.Exec("DELETE FROM grants_direct WHERE account_id=?", actor.ID)
	check(err)
	call("PUT", path, access{Groups: []int64{}}, 403, nil)
}
