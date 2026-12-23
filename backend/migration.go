package main

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

type migrationIssue struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}
type migrationReport struct {
	ID         string           `json:"id"`
	Revision   string           `json:"revision"`
	Status     string           `json:"status"`
	ExpiresAt  time.Time        `json:"expiresAt"`
	Version    string           `json:"version"`
	Algorithm  string           `json:"algorithm"`
	Legacy     []string         `json:"legacy"`
	Iterations int              `json:"iterations"`
	Total      int              `json:"total"`
	Ready      int              `json:"ready"`
	Conflicts  int              `json:"conflicts"`
	Skipped    int              `json:"skipped"`
	Imported   int              `json:"imported"`
	Issues     []migrationIssue `json:"issues"`
}

func (r *migrationReport) conflict(name, reason string) {
	r.Conflicts++
	if len(r.Issues) < 100 {
		if !validExistingName(name) {
			name = "*"
		} else {
			letters := []rune(name)
			visible := min(2, len(letters)-1)
			name = string(letters[:visible]) + strings.Repeat("*", len(letters)-visible)
		}
		r.Issues = append(r.Issues, migrationIssue{name, reason})
	}
}

func migrationFail(w http.ResponseWriter, err error) {
	switch err {
	case errMigration:
		fail(w, 400, err.Error())
	case errBatchExpired, errBatchState:
		fail(w, 409, err.Error())
	default:
		fail(w, 503, "unavailable")
	}
}

func (a *App) migrationRoutes(m *http.ServeMux) error {
	key, err := migrationKey(a.dataDir)
	if err != nil {
		return err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return err
	}
	const path = "/api/v1/admin/migrations"
	m.HandleFunc("GET "+path, a.require("migration.preview", a.listMigrations))
	m.HandleFunc("POST "+path, a.require("migration.preview", func(w http.ResponseWriter, r *http.Request, u *User) {
		if !a.allow(r.Context(), "migration:create:"+a.ip(r), 20, time.Minute) {
			fail(w, 429, "rate_limited")
			return
		}
		id := strings.ReplaceAll(uuid.NewString(), "-", "")
		expires := time.Now().UTC().Truncate(time.Second).Add(24 * time.Hour)
		report := migrationReport{ID: id, Status: "created", ExpiresAt: expires, Legacy: []string{}, Issues: []migrationIssue{}}
		data, _ := json.Marshal(report)
		if _, err := a.db.ExecContext(r.Context(), `INSERT INTO migration_batches(id,state,report,expires_at) VALUES(?, 'created', ?, ?)`, id, string(data), expires); err != nil {
			migrationFail(w, err)
			return
		}
		config, _ := json.MarshalIndent(map[string]any{"format": migrationFormat, "batch": id, "expiresAt": expires, "publicKey": base64.StdEncoding.EncodeToString(public)}, "", "  ")
		a.audit(r, u.ID, "migration.create", id)
		respond(w, 201, map[string]any{"id": id, "config": string(config), "expiresAt": expires})
	}))
	// Bound the number of JWE buffers regardless of the number of concurrent operators.
	uploads := make(chan struct{}, 1)
	m.HandleFunc("POST "+path+"/{id}/preview", a.require("migration.preview", func(w http.ResponseWriter, r *http.Request, u *User) {
		select {
		case uploads <- struct{}{}:
			defer func() { <-uploads }()
		default:
			fail(w, 429, "rate_limited")
			return
		}
		report, err := a.previewMigration(w, r, key)
		if err != nil {
			migrationFail(w, err)
			return
		}
		a.audit(r, u.ID, "migration.preview", report.ID)
		respond(w, 200, report)
	}))
	m.HandleFunc("POST "+path+"/{id}/execute", a.require("migration.execute", func(w http.ResponseWriter, r *http.Request, u *User) {
		var input struct {
			Revision string `json:"revision"`
		}
		if !decode(w, r, &input) {
			return
		}
		var report migrationReport
		for {
			if err := a.migrationChunk(r.Context(), u, r.PathValue("id"), input.Revision, &report); err != nil {
				migrationFail(w, err)
				return
			}
			if report.Status == "done" {
				break
			}
		}
		a.audit(r, u.ID, "migration.execute", report.ID)
		respond(w, 200, report)
	}))
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			_, err := a.db.ExecContext(ctx, `DELETE s FROM migration_stage s JOIN migration_batches b ON s.batch_id=b.id WHERE b.expires_at<=UTC_TIMESTAMP()`)
			cancel()
			if err != nil {
				log.Print("migration stage cleanup unavailable")
			}
			<-ticker.C
		}
	}()
	return nil
}

func (a *App) listMigrations(w http.ResponseWriter, r *http.Request, u *User) {
	rows, err := a.db.QueryContext(r.Context(), `SELECT report FROM migration_batches ORDER BY created_at DESC,id DESC LIMIT 100`)
	if err != nil {
		migrationFail(w, err)
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var data []byte
		if err = rows.Scan(&data); err != nil {
			migrationFail(w, err)
			return
		}
		items = append(items, data)
	}
	if err = rows.Err(); err != nil {
		migrationFail(w, err)
		return
	}
	respond(w, 200, map[string]any{"items": items})
}

func lockMigration(ctx context.Context, tx *sql.Tx, id string, report *migrationReport) (string, error) {
	if !batchPattern.MatchString(id) {
		return "", errMigration
	}
	var data []byte
	var source string
	err := tx.QueryRowContext(ctx, `SELECT source_id,report FROM migration_batches WHERE id=? FOR UPDATE`, id).Scan(&source, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errBatchState
	}
	if err != nil {
		return "", err
	}
	if err = json.Unmarshal(data, report); err != nil {
		return "", err
	}
	if report.Status != "done" && !time.Now().Before(report.ExpiresAt) {
		return "", errBatchExpired
	}
	return source, nil
}

func saveMigration(ctx context.Context, tx *sql.Tx, report *migrationReport) error {
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE migration_batches SET report=?,state=? WHERE id=?`, string(data), report.Status, report.ID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (a *App) previewMigration(w http.ResponseWriter, r *http.Request, key *rsa.PrivateKey) (migrationReport, error) {
	ctx, id := r.Context(), r.PathValue("id")
	var report migrationReport
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return report, errMigration
	}
	defer r.MultipartForm.RemoveAll()
	form := r.MultipartForm
	files := form.File["file"]
	if len(form.File) != 1 || len(files) != 1 || !strings.HasSuffix(strings.ToLower(files[0].Filename), ".hyc") {
		return report, errMigration
	}
	for name, values := range form.Value {
		if name != "offline" || len(values) != 1 || (values[0] != "true" && values[0] != "false") {
			return report, errMigration
		}
	}
	file, err := files[0].Open()
	if err != nil {
		return report, errMigration
	}
	defer file.Close()
	encrypted, err := io.ReadAll(file)
	if err != nil {
		return report, errMigration
	}
	header, rows, err := openMigration(key, id, encrypted)
	if err != nil {
		return report, err
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	if _, err = lockMigration(ctx, tx, id, &report); err != nil {
		return report, err
	}
	if report.Status != "created" && report.Status != "ready" {
		return report, errBatchState
	}
	report = migrationReport{ID: id, Status: "ready", Revision: token(), ExpiresAt: report.ExpiresAt, Version: header.Version, Algorithm: header.Algorithm, Legacy: header.Legacy, Iterations: header.Iterations, Total: len(rows), Issues: []migrationIssue{}}
	rows = report.resolve(rows, r.PostFormValue("offline") == "true")
	if _, err = tx.ExecContext(ctx, `UPDATE migration_batches SET source_id=?,source_key=? WHERE id=?`, header.Source, header.SourceKey, id); err != nil {
		return report, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM migration_stage WHERE batch_id=?`, id); err != nil {
		return report, err
	}
	for len(rows) > 0 {
		n := min(len(rows), 500)
		args := make([]any, 0, n*4)
		for _, row := range rows[:n] {
			legacy, err := json.Marshal(row.Credential)
			if err != nil {
				return report, err
			}
			args = append(args, id, row.RealName, row.UUID, string(legacy))
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO migration_stage(batch_id,name,uuid,legacy) VALUES `+strings.TrimSuffix(strings.Repeat("(?,?,?,?),", n), ","), args...)
		if err != nil {
			return report, err
		}
		rows = rows[n:]
	}
	report.Ready = report.Total - report.Conflicts
	if err = checkMigrationConflicts(ctx, tx, &report, header.Source, ""); err != nil {
		return report, err
	}
	return report, saveMigration(ctx, tx, &report)
}

// Exclude both sides of MySQL collation ties before comparing source identities.
// A repeat import after a rename on the target must still be a no-op.
func checkMigrationConflicts(ctx context.Context, tx *sql.Tx, report *migrationReport, source, through string) error {
	rows, err := tx.QueryContext(ctx, `SELECT s.name,CASE
  WHEN EXISTS (SELECT 1 FROM migration_stage other WHERE other.batch_id=s.batch_id AND other.name=s.name AND other.uuid<>s.uuid) THEN 'name_conflict'
  WHEN prior.id IS NOT NULL THEN IF(prior.uuid=s.uuid,'skip','source_conflict')
  WHEN account.id IS NOT NULL OR EXISTS (SELECT 1 FROM names n WHERE n.name=s.name AND n.reserved_until>UTC_TIMESTAMP()) THEN 'name_conflict'
  WHEN profile.id IS NOT NULL THEN 'uuid_conflict' ELSE '' END AS reason
  FROM migration_stage s
  LEFT JOIN migration_identities i ON i.source_id=? AND i.name=s.name
  LEFT JOIN accounts prior ON prior.id=i.account_id
  LEFT JOIN accounts account ON account.is_root=0 AND account.username=s.name
  LEFT JOIN accounts profile ON profile.uuid=s.uuid
  WHERE s.batch_id=? AND (?='' OR s.name<=?) ORDER BY s.name`, source, report.ID, through, through)
	if err != nil {
		return err
	}
	defer rows.Close()
	var remove []any
	for rows.Next() {
		var name, reason string
		if err = rows.Scan(&name, &reason); err != nil {
			return err
		}
		if reason == "" {
			continue
		}
		remove = append(remove, name)
		report.Ready--
		if reason == "skip" {
			report.Skipped++
		} else {
			report.conflict(name, reason)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for len(remove) > 0 {
		n := min(len(remove), 500)
		_, err = tx.ExecContext(ctx, `DELETE FROM migration_stage WHERE batch_id=? AND name IN (`+strings.TrimSuffix(strings.Repeat("?,", n), ",")+")", append([]any{report.ID}, remove[:n]...)...)
		if err != nil {
			return err
		}
		remove = remove[n:]
	}
	return nil
}

// One durable, retryable checkpoint. Locking the batch serializes execution and re-preview.
func (a *App) migrationChunk(ctx context.Context, actor *User, id, revision string, report *migrationReport) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	source, err := lockMigration(ctx, tx, id, report)
	if err != nil {
		return err
	}
	if revision == "" || revision != report.Revision {
		return errBatchState
	}
	if report.Status == "done" {
		return nil
	}
	if report.Status != "ready" && report.Status != "running" {
		return errBatchState
	}
	operator, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userCols+` FROM accounts WHERE id=? FOR UPDATE`, actor.ID))
	if err != nil {
		return err
	}
	if err = loadPermissions(ctx, tx, operator); err != nil {
		return err
	}
	if operator.Version != actor.Version || !operator.MFA || !operator.active() || !operator.Can("migration.execute") {
		return errBatchState
	}
	report.Status = "running"
	if report.Ready > 0 {
		var upper string
		err = tx.QueryRowContext(ctx, `SELECT MAX(name) FROM (SELECT name FROM migration_stage WHERE batch_id=? ORDER BY name LIMIT 500) AS chunk`, id).Scan(&upper)
		if err != nil {
			return err
		}
		if err = checkMigrationConflicts(ctx, tx, report, source, upper); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO accounts(username,uuid,password_hash,must_change,legacy)
    SELECT name,uuid,'',0,legacy FROM migration_stage WHERE batch_id=? AND name<=?`, id, upper)
		if err != nil {
			return err
		}
		added, err := result.RowsAffected()
		if err != nil {
			return err
		}
		result, err = tx.ExecContext(ctx, `INSERT INTO migration_identities(source_id,name,account_id,batch_id)
    SELECT ?,s.name,a.id,s.batch_id FROM migration_stage s JOIN accounts a ON a.uuid=s.uuid AND a.username=s.name AND a.is_root=0
    WHERE s.batch_id=? AND s.name<=?`, source, id, upper)
		if err != nil {
			return err
		}
		linked, err := result.RowsAffected()
		if err != nil || linked != added {
			return errBatchState
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM migration_stage WHERE batch_id=? AND name<=?`, id, upper); err != nil {
			return err
		}
		report.Imported += int(added)
		report.Ready -= int(added)
	}
	if report.Ready == 0 {
		report.Status = "done"
	}
	return saveMigration(ctx, tx, report)
}
