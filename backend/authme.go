package main

import (
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// Used only until the first successful login. The exporter identifies the
// algorithm from the source configuration; never try alternatives on failure.
type LegacyCredential struct {
	Algorithm string `json:"algorithm"`
	Hash      string `json:"hash"`
	Salt      string `json:"salt"`
}

type passwordCheck func(string) bool

func (c LegacyCredential) valid() bool { return c.verifier() != nil }

func (c LegacyCredential) matches(password string) bool {
	check := c.verifier()
	if check == nil || password == "" {
		return false
	}
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return check(password)
}

var authmeSHA = regexp.MustCompile(`^\$SHA\$([a-zA-Z0-9]{1,128})\$([0-9a-f]{64})$`)
var authmeBcrypt = regexp.MustCompile(`^\$2[aby]\$(0[4-9]|1[0-4])\$[./A-Za-z0-9]{53}$`)

func (c LegacyCredential) verifier() passwordCheck {
	if len(c.Hash) > 512 || len(c.Salt) > 128 {
		return nil
	}
	separate := c.Algorithm == "SALTEDSHA256" || c.Algorithm == "SALTEDSHA512" || c.Algorithm == "DOUBLE_SHA512"
	if separate != (c.Salt != "") {
		return nil
	}
	switch c.Algorithm {
	case "SHA256":
		m := authmeSHA.FindStringSubmatch(c.Hash)
		if m == nil {
			return nil
		}
		return func(p string) bool { return equalString(digest(digest(p)+m[1]), m[2]) }
	case "BCRYPT", "BCRYPT2Y":
		if !authmeBcrypt.MatchString(c.Hash) {
			return nil
		}
		return func(p string) bool {
			return len(p) <= 72 && bcrypt.CompareHashAndPassword([]byte(c.Hash), []byte(p)) == nil
		}
	case "ARGON2", "ARGON2ID":
		return c.argonVerifier()
	case "PBKDF2", "PBKDF2BASE64", "PBKDF2DJANGO":
		return c.pbkdfVerifier()
	case "SALTEDSHA256", "SALTEDSHA512", "DOUBLE_SHA512", "SHA512", "SHA1", "MD5", "DOUBLEMD5":
		return c.hexVerifier()
	}
	return nil
}

func equalString(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (c LegacyCredential) hexVerifier() passwordCheck {
	var sum func(string) string
	switch c.Algorithm {
	case "SALTEDSHA256":
		sum = digest
	case "SHA512", "SALTEDSHA512", "DOUBLE_SHA512":
		sum = func(s string) string { return fmt.Sprintf("%x", sha512.Sum512([]byte(s))) }
	case "SHA1":
		sum = func(s string) string { return fmt.Sprintf("%x", sha1.Sum([]byte(s))) }
	case "MD5", "DOUBLEMD5":
		sum = func(s string) string { return fmt.Sprintf("%x", md5.Sum([]byte(s))) }
	default:
		return nil
	}
	if _, err := hex.DecodeString(c.Hash); err != nil || len(c.Hash) != len(sum("")) || strings.ToLower(c.Hash) != c.Hash {
		return nil
	}
	return func(p string) bool {
		if c.Algorithm == "DOUBLE_SHA512" || c.Algorithm == "DOUBLEMD5" {
			p = sum(p)
		}
		return equalString(sum(p+c.Salt), c.Hash)
	}
}

func (c LegacyCredential) argonVerifier() passwordCheck {
	f := strings.Split(c.Hash, "$")
	variant, derive := "argon2i", argon2.Key
	if c.Algorithm == "ARGON2ID" {
		variant, derive = "argon2id", argon2.IDKey
	}
	if len(f) != 6 || f[0] != "" || f[1] != variant || f[2] != "v=19" {
		return nil
	}
	var memory, iterations uint32
	var lanes uint8
	const format = "m=%d,t=%d,p=%d"
	if _, err := fmt.Sscanf(f[3], format, &memory, &iterations, &lanes); err != nil ||
		fmt.Sprintf(format, memory, iterations, lanes) != f[3] || lanes < 1 || lanes > 8 ||
		memory < 8*uint32(lanes) || memory > 65536 || iterations < 1 || iterations > 10 {
		return nil
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(f[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return nil
	}
	want, err := base64.RawStdEncoding.Strict().DecodeString(f[5])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return nil
	}
	return func(p string) bool {
		got := derive([]byte(p), salt, iterations, memory, lanes, uint32(len(want)))
		return subtle.ConstantTimeCompare(got, want) == 1
	}
}

func (c LegacyCredential) pbkdfVerifier() passwordCheck {
	f := strings.Split(c.Hash, "$")
	if len(f) != 4 {
		return nil
	}
	rounds, err := strconv.Atoi(f[1])
	if err != nil || rounds < 1 || rounds > 2000000 {
		return nil
	}
	salt := []byte(f[2])
	var want []byte
	if c.Algorithm == "PBKDF2BASE64" {
		salt, err = base64.StdEncoding.Strict().DecodeString(f[2])
		if err != nil || f[0] != "pbkdf2" {
			return nil
		}
	} else if f[0] != "pbkdf2_sha256" || len(f[2]) != utf8.RuneCountInString(f[2]) {
		return nil
	}
	if c.Algorithm == "PBKDF2" {
		want, err = hex.DecodeString(f[3])
	} else {
		want, err = base64.StdEncoding.Strict().DecodeString(f[3])
	}
	if err != nil || len(salt) == 0 || len(salt) > 128 || (len(want) != 32 && len(want) != 64) {
		return nil
	}
	return func(p string) bool {
		// Do not collapse non-ASCII characters to '?' as the old Django adapter did.
		if c.Algorithm == "PBKDF2DJANGO" && len(p) != utf8.RuneCountInString(p) {
			return false
		}
		got, err := pbkdf2.Key(sha256.New, p, salt, rounds, len(want))
		return err == nil && subtle.ConstantTimeCompare(got, want) == 1
	}
}
