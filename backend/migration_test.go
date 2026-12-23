package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"maps"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestMigrationIdentities(t *testing.T) {
	credential := LegacyCredential{Algorithm: "SHA256", Hash: "$SHA$synthetic$" + strings.Repeat("a", 64)}
	row := func(name, id string) migrationIdentity {
		return migrationIdentity{Name: strings.ToLower(name), RealName: name, UUID: id, Credential: credential, SecondFactor: "none"}
	}
	const duplicate = "683543f8-439b-4a08-8217-579089a01cbd"
	rows := []migrationIdentity{
		row("Steve", ""), row("Alex", "99dfe245-d8fb-4eba-8963-cd994274a901"),
		{Name: "unknown"}, row("Alpha", ""), row("ALPHA", ""),
		row("TestOne", duplicate), row("TestTwo", duplicate), row("BadID", "malformed"),
	}
	report := migrationReport{Algorithm: "SHA256"}
	out := report.resolve(rows, true)
	if len(out) != 2 || out[0].UUID != "5627dd98e6be3c21b8a8e92344183641" || out[1].UUID != "99dfe245d8fb4eba8963cd994274a901" || report.Conflicts != 6 {
		t.Fatalf("unexpected identity resolution: %+v", report)
	}
	if len(report.resolve([]migrationIdentity{row("Steve", "")}, false)) != 0 || report.Issues[6].Reason != "missing_uuid" {
		t.Fatal("offline mode not confirmed")
	}
}

func TestMigrationCredentialPolicy(t *testing.T) {
	valid := LegacyCredential{Algorithm: "SHA256", Hash: "$SHA$synthetic$" + strings.Repeat("a", 64)}
	for _, tc := range []struct {
		credential     LegacyCredential
		factor, reason string
	}{
		{valid, "", "second_factor"},
		{valid, "unknown", "second_factor"},
		{valid, "required", "second_factor"},
		{LegacyCredential{}, "none", "unsupported_credential"},
		{LegacyCredential{Algorithm: "SHA256", Hash: "malformed"}, "none", "unsupported_credential"},
		// A supported algorithm must also be declared by the source.
		{LegacyCredential{Algorithm: "MD5", Hash: strings.Repeat("b", 32)}, "none", "unsupported_credential"},
	} {
		report := migrationReport{Algorithm: "SHA256"}
		rows := []migrationIdentity{{Name: "steve", RealName: "Steve", Credential: tc.credential, SecondFactor: tc.factor}}
		if len(report.resolve(rows, true)) != 0 || len(report.Issues) != 1 || report.Issues[0].Reason != tc.reason {
			t.Fatalf("expected %s, got %+v", tc.reason, report)
		}
	}
}

func TestMigrationSignature(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&origin.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	encrypter, err := jose.NewEncrypter(jose.A256GCM, jose.Recipient{Algorithm: jose.RSA_OAEP_256, Key: &key.PublicKey}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const batch = "12345678123456781234567812345678"
	header := migrationManifest{Format: migrationFormat, Batch: batch, Source: uuid.NewString(), Version: "5.6.0", Algorithm: "SHA256", Legacy: []string{}, SourceKey: der}
	for _, mode := range []string{"signed", "unsigned", "tampered", "missing-key", "wrong-version"} {
		h := header
		if mode == "missing-key" {
			h.SourceKey = nil
		}
		if mode == "wrong-version" {
			h.Format--
		}
		manifest, err := json.Marshal(h)
		if err != nil {
			t.Fatal(err)
		}
		body := string(manifest) + "\n" + `{"name":"test","realName":"Test","uuid":"","secondFactor":"unknown"}` + "\n"
		sum := sha256.Sum256([]byte(body))
		signature, err := ecdsa.SignASN1(rand.Reader, origin, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		if mode == "unsigned" {
			signature = nil
		}
		if mode == "tampered" {
			body = strings.Replace(body, "unknown", "none", 1)
		}
		trailer, err := json.Marshal(map[string]any{"complete": 1, "signature": signature})
		if err != nil {
			t.Fatal(err)
		}
		obj, err := encrypter.Encrypt([]byte(body + string(trailer) + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		blob, err := obj.CompactSerialize()
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = openMigration(key, batch, []byte(blob)); (err == nil) != (mode == "signed") {
			t.Fatalf("signature case %s: %v", mode, err)
		}
	}
}

func previewFixture(t *testing.T, a *App, key *rsa.PrivateKey, id string, encrypted []byte, filenames ...string) (migrationReport, error) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, name := range filenames {
		file, err := form.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write(encrypted); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.WriteField("offline", "true"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.SetPathValue("id", id)
	return a.previewMigration(httptest.NewRecorder(), req, key)
}

// Opt in with an empty MySQL schema and both Gradle-packaged exporters.
// An isolated Redis enables the real Web and game first-login paths as well.
func TestMigrationInterop(t *testing.T) {
	dsn := os.Getenv("HYC_MIGRATION_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a dedicated empty test schema and both packaged exporters")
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
	count := func(want int, query string, args ...any) {
		t.Helper()
		var n int
		check(db.QueryRow(query, args...).Scan(&n))
		if n != want {
			t.Fatalf("%s: got %d, want %d", query, n, want)
		}
	}
	count(0, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()`)
	ctx := t.Context()
	a := &App{db: db, dataDir: t.TempDir()}
	if endpoint := os.Getenv("HYC_MIGRATION_TEST_REDIS_URL"); endpoint != "" {
		opt, err := redis.ParseURL(endpoint)
		check(err)
		a.rdb = redis.NewClient(opt)
		defer a.rdb.Close()
		a.config.Store(&Settings{Captcha: "off"})
	}
	check(a.migrate(ctx))
	result, err := db.Exec(`INSERT INTO accounts(username,is_root,password_hash,mfa_secret) VALUES('test_operator',1,'!disabled','synthetic')`)
	check(err)
	operatorID, err := result.LastInsertId()
	check(err)
	operator := &User{ID: operatorID, Version: 1}
	key, err := migrationKey(a.dataDir)
	check(err)
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	check(err)
	dir := t.TempDir()
	for round, variant := range []string{"legacy", "modern"} {
		id := strings.ReplaceAll(uuid.NewString(), "-", "")
		expires := time.Now().UTC().Add(time.Hour)
		config, err := json.Marshal(map[string]any{"format": migrationFormat, "batch": id, "expiresAt": expires, "publicKey": base64.StdEncoding.EncodeToString(der)})
		check(err)
		check(os.WriteFile(filepath.Join(dir, "target.json"), config, 0600))
		report := migrationReport{ID: id, Status: "created", ExpiresAt: expires}
		raw, err := json.Marshal(report)
		check(err)
		_, err = db.Exec(`INSERT INTO migration_batches(id,state,report,expires_at) VALUES(?,?,?,?)`, id, report.Status, string(raw), expires)
		check(err)
		cp := strings.Join([]string{filepath.Join("..", "authme-exporter", "build", "libs", "HuanYuExporter-"+variant+".jar"), filepath.Join("..", "authme-exporter", variant, "build", "classes", "java", "test")}, string(os.PathListSeparator))
		jvm := env("HYC_TEST_JAVA_"+strings.ToUpper(variant), "java")
		if err = exec.CommandContext(ctx, jvm, "-cp", cp, "net.huanyu.exporter.Interop", dir).Run(); err != nil {
			if e, ok := err.(*exec.ExitError); ok {
				t.Fatalf("%s export failed: %s", variant, e)
			}
			t.Fatal(err)
		}
		encrypted, err := os.ReadFile(filepath.Join(dir, id+".hyc"))
		check(err)
		if _, _, err = openMigration(key, id, encrypted[:len(encrypted)-8]); err == nil {
			t.Fatal("accepted truncated package")
		}
		for _, files := range [][]string{{"synthetic.txt"}, {"first.hyc", "second.hyc"}} {
			if _, err = previewFixture(t, a, key, id, encrypted, files...); err != errMigration {
				t.Fatal("preview accepted invalid attachment set")
			}
		}
		report, err = previewFixture(t, a, key, id, encrypted, "synthetic.hyc")
		check(err)
		issues := map[string]int{}
		for _, issue := range report.Issues {
			issues[issue.Reason]++
		}
		if report.Version != "6.1.0-b2795" || report.Total != 510 || report.Conflicts != 6 || report.Iterations != 10000 || len(report.Legacy) != 2 ||
			!maps.Equal(issues, map[string]int{"missing_case": 1, "unsupported_credential": 1, "second_factor": 2, "name_conflict": 2}) ||
			report.Ready != (1-round)*504 || report.Skipped != round*504 {
			t.Fatalf("%s preflight: %+v", variant, report)
		}
		count(round*504, `SELECT COUNT(*) FROM accounts WHERE is_root=0`)
		count(report.Ready, `SELECT COUNT(*) FROM migration_stage WHERE batch_id=?`, id)
		count(0, `SELECT COUNT(*) FROM migration_batches WHERE report LIKE '%$SHA$%' OR report LIKE '%$2a$%'`)
		revision := report.Revision
		if err = a.migrationChunk(ctx, operator, id, "stale", &report); err != errBatchState {
			t.Fatal("stale confirmation accepted")
		}
		check(a.migrationChunk(ctx, operator, id, revision, &report))
		if round == 0 {
			if report.Imported != 500 || report.Ready != 4 || report.Status != "running" {
				t.Fatalf("checkpoint: %+v", report)
			}
			count(4, `SELECT COUNT(*) FROM migration_stage`)
			if err = a.migrationChunk(ctx, &User{ID: operatorID, Version: 0}, id, revision, &report); err != errBatchState {
				t.Fatal("revoked operator resumed import")
			}
		}
		report = migrationReport{}
		check(a.migrationChunk(ctx, operator, id, revision, &report))
		if report.Status != "done" || report.Imported != (1-round)*504 || report.Skipped != round*504 {
			t.Fatalf("bad completion: %+v", report)
		}
		count(0, `SELECT COUNT(*) FROM migration_stage`)
		count(504, `SELECT COUNT(*) FROM migration_identities`)
		count(0, `SELECT COUNT(*) FROM accounts WHERE username IN ('NoVerifier','TwoFactor','Unchecked','Missing')`)
		count(4, `SELECT COUNT(*) FROM accounts WHERE CAST(username AS BINARY) IN ('小明','星河Ab','José','Jose')`)
		count(1, `SELECT COUNT(*) FROM accounts WHERE username='星河ab' AND uuid='4cfb6b786e443ccd9cdfd3d3a3bdca79'`)
		count(1, `SELECT COUNT(*) FROM accounts WHERE username='长名123456789012345678901234567890'`)
		if round == 0 {
			count(504, `SELECT COUNT(*) FROM accounts WHERE is_root=0 AND legacy IS NOT NULL AND password_hash='' AND must_change=0 AND mfa_secret=''`)
			verifyImportedLogins(t, a)
			_, err = db.Exec(`UPDATE accounts SET username='Renamed',renamed_at=UTC_TIMESTAMP() WHERE username='Test2'`)
			check(err)
		}
		count(1, `SELECT COUNT(*) FROM accounts WHERE username='Renamed'`)
		if a.rdb != nil {
			count(2, `SELECT COUNT(*) FROM accounts WHERE username IN ('Steve','Alex') AND password_hash LIKE '$argon2id$%' AND legacy IS NULL AND version=2`)
		}
	}
}

func verifyImportedLogins(t *testing.T, a *App) {
	t.Helper()
	const password = "Synthetic-Player-42"
	for name, algorithm := range map[string]string{"Steve": "SHA256", "Alex": "BCRYPT"} {
		var raw []byte
		var credential LegacyCredential
		if err := a.db.QueryRow(`SELECT legacy FROM accounts WHERE username=?`, name).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if json.Unmarshal(raw, &credential) != nil || credential.Algorithm != algorithm || !credential.matches(password) {
			t.Fatalf("invalid synthetic %s verifier", algorithm)
		}
	}
	if a.rdb == nil {
		return
	}
	if player, err := a.gameLogin(httptest.NewRequest("POST", "/authenticate", nil), "星河ab", password); err != nil || player.Username != "星河Ab" {
		t.Fatalf("imported player failed to sign in with registration disabled: %v", err)
	}
	if _, err := a.gameLogin(httptest.NewRequest("POST", "/authenticate", nil), "Steve", "wrong"); err != denied {
		t.Fatal("invalid game password did not fail closed")
	}
	if _, err := a.gameLogin(httptest.NewRequest("POST", "/authenticate", nil), "Steve", password); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(creds{Username: "Alex", Password: password})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	a.login(w, httptest.NewRequest("POST", "/api/v1/login", bytes.NewReader(data)))
	if w.Code != 200 || len(w.Result().Cookies()) == 0 || bytes.Contains(w.Body.Bytes(), []byte("$2a$")) {
		t.Fatalf("Web first login failed or exposed a verifier (status %d)", w.Code)
	}
}
