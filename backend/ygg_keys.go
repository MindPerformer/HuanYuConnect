package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The service key signs textures and certifies chat keys. Player private keys
// are generated per request and never stored by this service.
type yggKeys struct {
	private   *rsa.PrivateKey
	publicDER []byte
}

func loadYggKeys(dir string) (*yggKeys, error) {
	path := filepath.Join(dir, "yggdrasil.pem")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		var key *rsa.PrivateKey
		key, err = rsa.GenerateKey(rand.Reader, 4096)
		if err != nil {
			return nil, err
		}
		// Publish the complete file without replacing an existing trust root.
		var tmp *os.File
		tmp, err = os.CreateTemp(dir, ".ygg-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		err = pem.Encode(tmp, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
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
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "RSA PRIVATE KEY" {
		return nil, errors.New("invalid yggdrasil.pem")
	}
	private, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	if private.Size() != 512 {
		return nil, errors.New("yggdrasil.pem must be a 4096-bit RSA key")
	}
	publicDER, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		return nil, err
	}
	return &yggKeys{private, publicDER}, nil
}

func (k *yggKeys) sign(payload []byte) (string, error) {
	// Authlib requires SHA1withRSA over these exact protocol payloads.
	digest := sha1.Sum(payload)
	sig, err := rsa.SignPKCS1v15(nil, k.private, crypto.SHA1, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

type yggCertificate struct {
	KeyPair struct {
		Public  string `json:"publicKey"`
		Private string `json:"privateKey"`
	} `json:"keyPair"`
	Signature   string    `json:"publicKeySignature"`
	SignatureV2 string    `json:"publicKeySignatureV2"`
	Expires     time.Time `json:"expiresAt"`
	Refresh     time.Time `json:"refreshedAfter"`
}

func (k *yggKeys) issueCertificate(uuid string) (*yggCertificate, error) {
	id, err := hex.DecodeString(uuid)
	if err != nil || len(id) != 16 {
		return nil, errors.New("invalid profile UUID")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	cert := &yggCertificate{Expires: now.Add(48 * time.Hour), Refresh: now.Add(24 * time.Hour)}
	// Minecraft uses RSA labels with PKCS#8 / SubjectPublicKeyInfo contents.
	cert.KeyPair.Private = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: private}))
	// 1.19 signs the textual key, with Java MIME Base64's 76-column wrapping.
	var text strings.Builder
	text.WriteString("-----BEGIN RSA PUBLIC KEY-----\n")
	encoded := base64.StdEncoding.EncodeToString(public)
	for len(encoded) > 0 {
		n := min(len(encoded), 76)
		text.WriteString(encoded[:n])
		text.WriteByte('\n')
		encoded = encoded[n:]
	}
	text.WriteString("-----END RSA PUBLIC KEY-----\n")
	cert.KeyPair.Public = text.String()
	expires := cert.Expires.UnixMilli()
	cert.Signature, err = k.sign([]byte(strconv.FormatInt(expires, 10) + cert.KeyPair.Public))
	if err != nil {
		return nil, err
	}
	// 1.19.1+ binds the certificate to all 16 UUID bytes, including leading zeros.
	payload := binary.BigEndian.AppendUint64(id, uint64(expires))
	cert.SignatureV2, err = k.sign(append(payload, public...))
	if err != nil {
		return nil, err
	}
	return cert, nil
}
