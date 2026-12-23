package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSkinDirectHost(t *testing.T) {
	store := skinStore{Type: "webdav", Hosts: []string{"drive.example", "storage.internal:8443"}}
	if !store.approvedLink(t.Context(), "https://STORAGE.internal:8443/file") {
		t.Fatal("explicit host and port rejected")
	}
	if !store.approvedLink(t.Context(), "https://drive.example/skin?temporary=1") {
		t.Fatal("approved host rejected")
	}
	for _, link := range []string{"http://drive.example/", "https://drive.example.evil/", "https://user@drive.example/", "https://drive.example:123/", "/skin"} {
		if store.approvedLink(t.Context(), link) {
			t.Fatalf("unexpected direct link: %s", link)
		}
	}
}

func TestSkinWildcardHost(t *testing.T) {
	ctx := t.Context()
	store := skinStore{Type: "webdav", Hosts: []string{"*"}}
	for _, link := range []string{"https://1.1.1.1/skin?temporary=1", "https://[2606:4700:4700::1111]:8443/a"} {
		if !store.approvedLink(ctx, link) || (&skinStore{}).approvedLink(ctx, link) {
			t.Fatalf("expected only wildcard to allow %s", link)
		}
	}
	for _, link := range []string{
		"http://1.1.1.1/file", "https://user@1.1.1.1/", "https://1.1.1.1/#frag", "https://1.1.1.1:65536/", "/file",
		"https://localhost/", "https://127.0.0.1/", "https://10.1.1.1/", "https://172.16.1.1/", "https://192.168.1.1/",
		"https://169.254.169.254/", "https://100.100.100.200/", "https://168.63.129.16/", "https://0.0.0.0/",
		"https://[::1]/", "https://[::ffff:127.0.0.1]/", "https://[fe80::1]/", "https://[fd00::1]/", "https://[2001:db8::1]/",
	} {
		if store.approvedLink(ctx, link) {
			t.Errorf("unexpected wildcard acceptance: %s", link)
		}
	}
	for _, tc := range []struct {
		addrs []string
		want  bool
	}{
		{[]string{"1.1.1.1", "2606:4700:4700::1111"}, true},
		{[]string{"1.1.1.1", "10.0.0.2"}, false}, {nil, false},
	} {
		lookup := func(context.Context, string, string) ([]netip.Addr, error) {
			var ips []netip.Addr
			for _, addr := range tc.addrs {
				ips = append(ips, netip.MustParseAddr(addr))
			}
			return ips, nil
		}
		if publicSkinHost(ctx, "cdn.example.", lookup) != tc.want {
			t.Errorf("unexpected DNS decision for %v", tc.addrs)
		}
	}
	// The transport must also reject a non-public address at connect time.
	if _, err := store.openSkinLink(ctx, "https://127.0.0.1/"); !errors.Is(err, errSkinDirect) {
		t.Fatalf("unexpected dial result: %v", err)
	}
}

func TestSkinWildcardDownload(t *testing.T) {
	const target = "https://1.1.1.1/texture.png?temporary=1"
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := r.BasicAuth(); !ok {
			t.Error("missing WebDAV authorization")
		}
		if r.URL.Path == "/private.png" {
			w.Header().Set("Location", "https://127.0.0.1/secret")
		} else {
			w.Header().Set("Location", target)
		}
		w.WriteHeader(http.StatusFound)
	}))
	defer origin.Close()
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.RequestURI != "/texture.png?temporary=1" {
			t.Error("unexpected anonymous download request")
		}
		w.Write([]byte("texture"))
	}))
	defer cdn.Close()
	// Route only this test's approved public destination to the local TLS fixture.
	transport := cdn.Client().Transport.(*http.Transport).Clone()
	transport.TLSClientConfig.ServerName = "example.com"
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "1.1.1.1:443" {
			return nil, errSkinDirect
		}
		return (&net.Dialer{}).DialContext(ctx, network, cdn.Listener.Addr().String())
	}
	prevDAV, prevCDN := skinHTTP.Transport, publicSkinHTTP.Transport
	skinHTTP.Transport, publicSkinHTTP.Transport = origin.Client().Transport, transport
	defer func() {
		skinHTTP.Transport, publicSkinHTTP.Transport = prevDAV, prevCDN
		transport.CloseIdleConnections()
	}()
	store := skinStore{Type: "webdav", URL: origin.URL, Username: "fixture", Password: token(), Hosts: []string{"*"}}
	for _, direct := range []bool{true, false} {
		if _, _, err := store.open(t.Context(), "private", direct); !errors.Is(err, errSkinDirect) {
			t.Fatal("non-public destination accepted")
		}
		body, link, err := store.open(t.Context(), "public", direct)
		if err != nil {
			t.Fatal(err)
		}
		if direct {
			if link != target || body != nil {
				t.Fatal("direct link not preserved")
			}
			// The storage test also reads the direct link back anonymously.
			body, err = store.openSkinLink(t.Context(), link)
			if err != nil {
				t.Fatal(err)
			}
		} else if link != "" {
			t.Fatal("proxy leaked direct link")
		}
		data, err := io.ReadAll(body)
		body.Close()
		if err != nil || string(data) != "texture" {
			t.Fatal("wrong download body")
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
