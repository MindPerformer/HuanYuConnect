package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestPlayerNamePolicy(t *testing.T) {
	for _, tc := range []struct {
		name            string
		ascii, extended bool
	}{
		{"Steve_123", true, true}, {"___", true, true}, {"ab", false, false},
		{"小明", false, true}, {"星河_Ab1", false, true}, {"José", false, true},
		{"あおい", false, true}, {"Привет", false, true}, {"한글", false, true},
		{strings.Repeat("星", 16), false, true}, {strings.Repeat("星", 17), false, false},
		{strings.Repeat("𠀀", 8), false, true}, {strings.Repeat("𠀀", 8) + "A", false, false},
		{"@root", false, false}, {"星", false, false}, {"a b", false, false},
		{"星\u200b河", false, false}, {"星\u3164河", false, false}, {"玩家§a", false, false},
		{"玩/家", false, false}, {"星\n河", false, false}, {"玩家\U0001f600", false, false},
	} {
		if (Settings{}).allowsNewName(tc.name) != tc.ascii || (Settings{AllowNonEnglishNames: true}).allowsNewName(tc.name) != tc.extended {
			t.Errorf("unexpected name policy for %q", tc.name)
		}
	}
}

func TestLongPlayerNames(t *testing.T) {
	for _, long := range []bool{false, true} {
		for _, multilingual := range []bool{false, true} {
			cfg := Settings{AllowLongNames: long, AllowNonEnglishNames: multilingual}
			for _, n := range []int{16, 17, 32, 33} {
				allowed := n <= 16 || (long && n <= 32)
				if cfg.allowsNewName(strings.Repeat("A", n)) != allowed ||
					cfg.allowsNewName(strings.Repeat("星", n)) != (allowed && multilingual) ||
					cfg.allowsNewName("𠀀"+strings.Repeat("a", n-2)) != (allowed && multilingual) {
					t.Errorf("length %d: long=%t multilingual=%t", n, long, multilingual)
				}
			}
		}
	}
}
func TestMigrationPlayerNames(t *testing.T) {
	cred := LegacyCredential{Algorithm: "SHA256", Hash: "$SHA$synthetic$" + strings.Repeat("a", 64)}
	report := migrationReport{Algorithm: cred.Algorithm}
	rows := report.resolve([]migrationIdentity{
		{Name: "小明", RealName: "小明", UUID: "99dfe245-d8fb-4eba-8963-cd994274a901", Credential: cred, SecondFactor: "none"},
		{Name: "小星", RealName: "小星"},
		{Name: "玩家a", RealName: "玩家A"}, {Name: "玩家A", RealName: "玩家a"},
	}, false)
	if len(rows) != 1 || rows[0].UUID != "99dfe245d8fb4eba8963cd994274a901" || rows[0].RealName != "小明" {
		t.Fatal("source identity was not preserved")
	}
	if report.Conflicts != 3 || report.Issues[0] != (migrationIssue{"小*", "missing_uuid"}) || report.Issues[1] != (migrationIssue{"玩家*", "name_conflict"}) {
		t.Fatalf("bad conflict report: %+v", report.Issues)
	}
}

func TestPlayerNameSetting(t *testing.T) {
	dsn, endpoint := os.Getenv("HYC_YGG_TEST_DSN"), os.Getenv("HYC_YGG_TEST_REDIS_URL")
	if dsn == "" || endpoint == "" {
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
	opt, err := redis.ParseURL(endpoint)
	check(err)
	a := &App{db: db, rdb: redis.NewClient(opt), dataDir: t.TempDir()}
	defer a.rdb.Close()
	check(a.migrate(t.Context()))
	check(a.loadSettings())
	check(a.loadSkinStores())
	var original []byte
	check(db.QueryRow("SELECT data FROM settings WHERE id=1").Scan(&original))
	defer db.Exec("UPDATE settings SET data=? WHERE id=1", string(original))
	operator := &User{ID: -1, Permissions: []string{"settings.general"}}
	defer db.Exec("DELETE FROM audit WHERE actor=?", operator.ID)
	set := func(enabled, long bool, actor *User, status int) {
		t.Helper()
		data, err := json.Marshal(map[string]any{"allowNonEnglishNames": enabled, "allowLongNames": long})
		check(err)
		w := httptest.NewRecorder()
		a.patchSettings(w, httptest.NewRequest("PATCH", "/", bytes.NewReader(data)), actor)
		if w.Code != status {
			t.Fatalf("settings: HTTP %d, want %d", w.Code, status)
		}
		if status != 200 {
			return
		}
		check(a.loadSettings())
		view := httptest.NewRecorder()
		a.configView(view, httptest.NewRequest("GET", "/", nil), nil)
		var config map[string]any
		check(json.Unmarshal(view.Body.Bytes(), &config))
		if config["allowNonEnglishNames"] != enabled || config["allowLongNames"] != long {
			t.Fatal("public setting did not persist")
		}
		cfg := a.settings()
		cfg.Registration, cfg.Captcha = true, "off"
		a.config.Store(&cfg)
	}
	set(false, false, operator, 200)
	set(true, true, &User{Permissions: []string{"players.create"}}, 403)
	input := creds{Username: "玩家Ab" + digest(token())[:28], Password: token()}
	register := func(status int) User {
		t.Helper()
		data, err := json.Marshal(input)
		check(err)
		w := httptest.NewRecorder()
		a.register(w, httptest.NewRequest("POST", "/api/v1/register", bytes.NewReader(data)))
		if w.Code != status {
			t.Fatalf("registration: HTTP %d, want %d", w.Code, status)
		}
		var player User
		check(json.Unmarshal(w.Body.Bytes(), &player))
		return player
	}
	register(400)
	set(true, false, operator, 200)
	register(400)
	set(false, true, operator, 200)
	register(400)
	set(true, true, operator, 200)
	player := register(200)
	defer db.Exec("DELETE FROM accounts WHERE id=?", player.ID)
	defer db.Exec("DELETE FROM web_sessions WHERE account_id=?", player.ID)
	if player.Username != input.Username || player.UUID == "" {
		t.Fatal("name or UUID missing after registration")
	}
	input.Username = strings.ToLower(input.Username)
	if _, code := a.create(t.Context(), input, true); code != "username_taken" {
		t.Fatalf("duplicate: %s", code)
	}
	set(false, false, operator, 200)
	if _, code := a.create(t.Context(), input, true); code != "invalid_username" {
		t.Fatalf("admin create: %s", code)
	}
	if code := a.rename(t.Context(), nil, &player, "新角色", true); code != "invalid_username" {
		t.Fatalf("admin rename: %s", code)
	}
	existing, err := a.loginUser(httptest.NewRequest("POST", "/", nil), input.Username, input.Password, "", false)
	check(err)
	if existing.UUID != player.UUID || existing.Username != player.Username {
		t.Fatal("setting changed existing identity")
	}
}
