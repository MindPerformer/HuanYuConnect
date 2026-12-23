package main

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
)

const migrationFormat = 2

var (
	errMigration     = errors.New("migration_invalid")
	errBatchState    = errors.New("migration_state")
	errBatchExpired  = errors.New("migration_expired")
	batchPattern     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	algorithmPattern = regexp.MustCompile(`^[a-zA-Z0-9_]{1,50}$`)
)

// The destination key only decrypts migration packages.
func migrationKey(dir string) (*rsa.PrivateKey, error) {
	path := filepath.Join(dir, "migration.der")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key, err := rsa.GenerateKey(rand.Reader, 3072)
		if err != nil {
			return nil, err
		}
		tmp, err := os.CreateTemp(dir, ".migration-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		_, err = tmp.Write(x509.MarshalPKCS1PrivateKey(key))
		if err == nil {
			err = tmp.Sync()
		}
		if closeErr := tmp.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
		if err = os.Link(tmp.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		return migrationKey(dir)
	}
	if err != nil {
		return nil, err
	}
	key, err := x509.ParsePKCS1PrivateKey(data)
	if err != nil || key.N.BitLen() < 3072 {
		return nil, errors.New("invalid migration.der")
	}
	return key, nil
}

type migrationManifest struct {
	Format                            int
	Batch, Source, Version, Algorithm string
	Legacy                            []string
	Iterations                        int
	SourceKey                         []byte
}

type migrationIdentity struct {
	Name, RealName, UUID string
	Credential           LegacyCredential
	SecondFactor         string
}

func migrationUUID(s string) string {
	if len(s) != 32 && len(s) != 36 {
		return ""
	}
	id, err := uuid.Parse(s)
	if err != nil || id == uuid.Nil {
		return ""
	}
	return strings.ReplaceAll(id.String(), "-", "")
}

func migrationSourceKey(der []byte) (*ecdsa.PublicKey, error) {
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, errMigration
	}
	pk, ok := k.(*ecdsa.PublicKey)
	if !ok || pk.Curve != elliptic.P256() {
		return nil, errMigration
	}
	return pk, nil
}

func strictLine(line []byte, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	return dec.Decode(v) == nil && dec.Decode(new(any)) == io.EOF
}

func openMigration(key *rsa.PrivateKey, batch string, encrypted []byte) (migrationManifest, []migrationIdentity, error) {
	var header migrationManifest
	if len(encrypted) > 31<<20 || bytes.IndexByte(encrypted, '.') > 256 {
		return header, nil, errMigration
	}
	obj, err := jose.ParseEncryptedCompact(string(encrypted), []jose.KeyAlgorithm{jose.RSA_OAEP_256}, []jose.ContentEncryption{jose.A256GCM})
	if err != nil || obj.Header.ExtraHeaders["zip"] != nil {
		return header, nil, errMigration
	}
	plain, err := obj.Decrypt(key)
	if err != nil || !utf8.Valid(plain) {
		return header, nil, errMigration
	}
	sc := bufio.NewScanner(bytes.NewReader(plain))
	sc.Buffer(make([]byte, 4096), 8192)
	if !sc.Scan() || !strictLine(sc.Bytes(), &header) || header.Format != migrationFormat || header.Batch != batch ||
		!batchPattern.MatchString(batch) || len(header.Version) == 0 || len(header.Version) > 96 ||
		!algorithmPattern.MatchString(header.Algorithm) || header.Legacy == nil || len(header.Legacy) > 64 || header.Iterations < 0 || len(header.SourceKey) > 128 {
		return header, nil, errMigration
	}
	origin, err := migrationSourceKey(header.SourceKey)
	if err != nil {
		return header, nil, err
	}
	header.Source = migrationUUID(header.Source)
	if header.Source == "" {
		return header, nil, errMigration
	}
	for _, alg := range header.Legacy {
		if !algorithmPattern.MatchString(alg) {
			return header, nil, errMigration
		}
	}
	var records []migrationIdentity
	for sc.Scan() {
		var row migrationIdentity
		if strictLine(sc.Bytes(), &row) {
			if len(row.Name) > 128 || len(row.RealName) > 128 || len(row.UUID) > 36 || len(records) >= 200000 {
				return header, nil, errMigration
			}
			records = append(records, row)
			continue
		}
		var end struct {
			Complete  int
			Signature []byte
		}
		if !strictLine(sc.Bytes(), &end) || end.Complete != len(records) || end.Complete == 0 || sc.Scan() || sc.Err() != nil {
			return header, nil, errMigration
		}
		// Signatures cover the original manifest and all identity lines, including LF.
		trailer := bytes.LastIndexByte(bytes.TrimSuffix(plain, []byte{'\n'}), '\n') + 1
		hash := sha256.Sum256(plain[:trailer])
		if !ecdsa.VerifyASN1(origin, hash[:], end.Signature) {
			return header, nil, errMigration
		}
		return header, records, nil
	}
	return header, nil, errMigration
}

// Always resolve the entire batch first: neither side of a duplicate is automatically merged.
func (report *migrationReport) resolve(rows []migrationIdentity, offline bool) []migrationIdentity {
	names, ids := map[string]int{}, map[string]int{}
	reasons := make([]string, len(rows))
	for i := range rows {
		row := &rows[i]
		row.Name = strings.ToLower(row.Name)
		names[row.Name]++
		if !playerName.MatchString(row.Name) {
			reasons[i] = "invalid_name"
			continue
		}
		if row.UUID != "" {
			row.UUID = migrationUUID(row.UUID)
			if row.UUID == "" {
				reasons[i] = "uuid_conflict"
				continue
			}
		}
		if !playerName.MatchString(row.RealName) || strings.ToLower(row.RealName) != row.Name {
			reasons[i] = "missing_case"
			continue
		}
		if row.UUID == "" && offline {
			// Matches Java UUID.nameUUIDFromBytes: no namespace prefix; never a credential.
			id := md5.Sum([]byte("OfflinePlayer:" + row.RealName))
			id[6] = id[6]&0x0f | 0x30
			id[8] = id[8]&0x3f | 0x80
			row.UUID = hex.EncodeToString(id[:])
		}
		if row.UUID == "" {
			reasons[i] = "missing_uuid"
			continue
		}
		ids[row.UUID]++
	}
	filtered := rows[:0]
	for i, row := range rows {
		reason := reasons[i]
		if names[row.Name] > 1 {
			reason = "name_conflict"
		} else if ids[row.UUID] > 1 {
			reason = "uuid_conflict"
		} else if reason == "" {
			// A missing second-factor state must never silently turn MFA off.
			alg := row.Credential.Algorithm
			switch {
			case row.SecondFactor != "none":
				reason = "second_factor"
			case (alg != report.Algorithm && !slices.Contains(report.Legacy, alg)) || !row.Credential.valid():
				reason = "unsupported_credential"
			}
		}
		if reason != "" {
			report.conflict(row.Name, reason)
			continue
		}
		filtered = append(filtered, row)
	}
	return filtered
}
