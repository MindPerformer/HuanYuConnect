package main

import (
	"bytes"
	"database/sql"
	"image"
	"image/color"
	"image/draw"
	"math/rand/v2"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSkinDirectHost(t *testing.T) {
	store := skinStore{Hosts: []string{"drive.example"}}
	if !store.approvedLink("https://drive.example/skin?temporary=1") {
		t.Fatal("approved host rejected")
	}
	for _, link := range []string{"http://drive.example/", "https://drive.example.evil/", "https://user@drive.example/", "https://drive.example:123/", "/skin"} {
		if store.approvedLink(link) {
			t.Fatalf("unexpected direct link: %s", link)
		}
	}
}

// Set HYC_SKIN_TEST_DSN to a disposable MySQL database with parseTime=true
// and multiStatements=true. This test runs the actual schema and file driver.
func TestSkinReclaimAndReattach(t *testing.T) {
	dsn := os.Getenv("HYC_SKIN_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated MySQL database")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	a := &App{db: db, dataDir: t.TempDir()}
	cfg := Settings{SkinStorage: "local", SkinMode: "redirect", SkinDailyLimit: 1}
	a.config.Store(&cfg)
	t.Setenv("HYC_SKIN_STORES", "")
	if err = a.loadSkinStores(); err != nil {
		t.Fatal(err)
	}
	if err = a.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := db.Exec("INSERT INTO accounts(username,uuid,password_hash) VALUES(?,REPLACE(UUID(),'-',''),'!')", token()[:16])
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DELETE FROM accounts WHERE id=?", id)
	defer db.Exec("DELETE FROM audit WHERE actor=?", id)
	defer db.Exec("DELETE FROM grants_direct WHERE account_id=?", id)
	user := &User{ID: id, Version: 1}
	req := httptest.NewRequestWithContext(ctx, "PUT", "/api/v1/skin", nil)
	apply := func(payload []byte) string {
		_, code := a.applySkin(req, user, id, cfg, "classic", payload)
		return code
	}
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	for x := 8; x < 12; x++ {
		img.Set(x, 0, color.NRGBA{uint8(rand.Uint32()), 0, 0, 255})
	}
	data, code := normalizeSkin(skinFixture(t, img), "classic")
	if code != "" {
		t.Fatal(code)
	}
	hash := digest(string(data))
	defer db.Exec("DELETE FROM skins WHERE hash=?", hash)
	texture := func(want int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/textures/"+hash, nil)
		r.SetPathValue("hash", hash)
		w := httptest.NewRecorder()
		a.texture(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || (want == 200 && !bytes.Equal(w.Body.Bytes(), data)) {
			t.Fatalf("texture: got %d, want %d", w.Code, want)
		}
	}
	if code = apply(data); code != "" {
		t.Fatal(code)
	}
	if code = apply(nil); code != "skin_limit" {
		t.Fatalf("daily limit: %q", code)
	}
	cfg.SkinDailyLimit = 10
	if code = apply(nil); code != "" {
		t.Fatal(code)
	}
	texture(404)
	result := make(chan error, 1)
	go func() { _, err := a.reclaimSkin(ctx, hash, time.Now().UTC()); result <- err }()
	code = apply(data)
	if err = <-result; err != nil || code != "" {
		t.Fatalf("reclaim: %v; reattach: %s", err, code)
	}
	texture(200)
	r := httptest.NewRequest("PUT", "/", strings.NewReader(`{"blocked":true}`))
	r.SetPathValue("hash", hash)
	w := httptest.NewRecorder()
	if _, err = db.Exec(`UPDATE accounts SET mfa_secret='fixture' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO grants_direct VALUES(?,JSON_ARRAY('skins.manage'))`, id); err != nil {
		t.Fatal(err)
	}
	a.blockSkin(w, r, user)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	texture(404)
	if removed, err := a.reclaimSkin(ctx, hash, time.Now().UTC()); err != nil || !removed {
		t.Fatalf("blocked cleanup: %v, %v", removed, err)
	}
	if code = apply(data); code != "skin_blocked" {
		t.Fatalf("lost fingerprint: %q", code)
	}
}
