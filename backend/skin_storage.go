package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Only server-configured stores can be selected in the dashboard. A store name
// identifies one physical directory/bucket for the lifetime of its objects.
type skinStore struct {
	Type, URL, Username, Password        string
	Hosts                                []string
	Bucket, Region, AccessKey, SecretKey string
	s3                                   *minio.Client
}

func (a *App) skinStores() []string { return slices.Sorted(maps.Keys(a.skinBackends)) }

func (a *App) loadSkinStores() error {
	stores := make(map[string]*skinStore)
	if s := os.Getenv("HYC_SKIN_STORES"); s != "" {
		if json.Unmarshal([]byte(s), &stores) != nil || stores == nil {
			return errors.New("invalid HYC_SKIN_STORES")
		}
	}
	namePattern := regexp.MustCompile(`^[A-Za-z0-9_-]{1,48}$`)
	for name, store := range stores {
		if name == "local" || !namePattern.MatchString(name) || store == nil {
			return errors.New("invalid or reserved skin storage name")
		}
		store.URL = strings.TrimRight(store.URL, "/")
		u, err := url.Parse(store.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("skin storage %s requires an HTTPS endpoint", name)
		}
		switch store.Type {
		case "webdav":
			if store.Username == "" || store.Password == "" {
				return fmt.Errorf("missing WebDAV credentials for %s", name)
			}
		case "s3":
			if u.Path != "" || store.Bucket == "" || store.AccessKey == "" || store.SecretKey == "" {
				return fmt.Errorf("invalid S3 configuration for %s", name)
			}
			store.s3, err = minio.New(u.Host, &minio.Options{Secure: true, Region: store.Region,
				Creds: credentials.NewStaticV4(store.AccessKey, store.SecretKey, "")})
			if err != nil {
				return fmt.Errorf("invalid S3 endpoint for %s", name)
			}
		default:
			return fmt.Errorf("unknown skin storage type for %s", name)
		}
	}
	dir := filepath.Join(a.dataDir, "skins")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	stores["local"] = &skinStore{Type: "local", URL: dir}
	a.skinBackends = stores
	return nil
}

// A WebDAV response may redirect to a different host. Never allow automatic
// redirects, even within the same site, as the first request carries Basic Auth.
var skinHTTP = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var errSkinDirect = errors.New("driver did not return an approved direct URL")

func (s *skinStore) dav(ctx context.Context, method, key string, data []byte) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, s.URL+"/"+key, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	r.SetBasicAuth(s.Username, s.Password)
	r.Header.Set("Cache-Control", "no-store")
	if method == "PUT" {
		r.Header.Set("Content-Type", "image/png")
	}
	if method == "PROPFIND" {
		r.Header.Set("Depth", "0")
	}
	return skinHTTP.Do(r)
}

func (s *skinStore) check(ctx context.Context) error {
	switch s.Type {
	case "local":
		_, err := os.Stat(s.URL)
		return err
	case "s3":
		ok, err := s.s3.BucketExists(ctx, s.Bucket)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("missing bucket")
		}
	case "webdav":
		resp, err := s.dav(ctx, "PROPFIND", "", nil)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMultiStatus {
			return errors.New("WebDAV directory unavailable")
		}
	}
	return nil
}

// A nil payload means deletion. Local files become visible atomically, and all
// drivers treat deletion of an already removed key as a successful retry.
func (s *skinStore) write(ctx context.Context, hash string, data []byte) error {
	key := hash + ".png"
	switch s.Type {
	case "s3":
		if data == nil {
			return s.s3.RemoveObject(ctx, s.Bucket, key, minio.RemoveObjectOptions{})
		}
		_, err := s.s3.PutObject(ctx, s.Bucket, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: "image/png", CacheControl: "no-store", DisableMultipart: true})
		return err
	case "webdav":
		method := "PUT"
		if data == nil {
			method = "DELETE"
		}
		resp, err := s.dav(ctx, method, key, data)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if data == nil && resp.StatusCode == 404 {
			return nil
		}
		switch resp.StatusCode {
		case 200, 201, 204:
			return nil
		default:
			return fmt.Errorf("WebDAV %s status %d", method, resp.StatusCode)
		}
	default:
		path := filepath.Join(s.URL, key)
		if data == nil {
			err := os.Remove(path)
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		f, err := os.CreateTemp(s.URL, ".upload-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(data)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		return os.Rename(f.Name(), path)
	}
}

func (s *skinStore) approvedLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" &&
		slices.ContainsFunc(s.Hosts, func(host string) bool { return strings.EqualFold(host, u.Host) })
}

// Only one result is populated: an authenticated source stream or a direct
// HTTPS URL. Proxy requests follow an approved URL with a fresh, anonymous GET.
func (s *skinStore) open(ctx context.Context, hash string, redirect bool) (io.ReadCloser, string, error) {
	key := hash + ".png"
	switch s.Type {
	case "local":
		f, err := os.Open(filepath.Join(s.URL, key))
		return f, "", err
	case "s3":
		if redirect {
			u, err := s.s3.PresignedGetObject(ctx, s.Bucket, key, 2*time.Minute, nil)
			if err != nil {
				return nil, "", err
			}
			return nil, u.String(), nil
		}
		obj, err := s.s3.GetObject(ctx, s.Bucket, key, minio.GetObjectOptions{})
		return obj, "", err
	default:
		resp, err := s.dav(ctx, "GET", key, nil)
		if err != nil {
			return nil, "", err
		}
		if resp.StatusCode == 200 && !redirect {
			return resp.Body, "", nil
		}
		resp.Body.Close()
		link := resp.Header.Get("Location")
		if resp.StatusCode != http.StatusFound || !s.approvedLink(link) {
			return nil, "", errSkinDirect
		}
		if redirect {
			return nil, link, nil
		}
		body, err := openSkinLink(ctx, link)
		return body, "", err
	}
}

func openSkinLink(ctx context.Context, link string) (io.ReadCloser, error) {
	r, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return nil, err
	}
	resp, err := skinHTTP.Do(r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, errSkinDirect
	}
	return resp.Body, nil
}
