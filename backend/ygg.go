package main

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const yggRoot = "/api/yggdrasil"

type yggServer struct {
	*App
	keys     *yggKeys
	skinHost string
}

func (a *App) yggRoutes(m *http.ServeMux) error {
	keys, err := loadYggKeys(a.dataDir)
	if err != nil {
		return fmt.Errorf("Yggdrasil service key: %w", err)
	}
	texture, err := url.Parse(a.textureURL)
	if err != nil || texture.Hostname() == "" {
		return fmt.Errorf("invalid texture URL")
	}
	y := &yggServer{a, keys, texture.Hostname()}
	routes := http.NewServeMux()
	routes.HandleFunc("GET "+yggRoot, y.metadata)
	routes.HandleFunc("GET "+yggRoot+"/{$}", y.metadata)
	routes.HandleFunc("POST "+yggRoot+"/authserver/authenticate", y.authenticate)
	routes.HandleFunc("POST "+yggRoot+"/authserver/signout", y.authenticate)
	routes.HandleFunc("POST "+yggRoot+"/authserver/validate", y.useToken)
	routes.HandleFunc("POST "+yggRoot+"/authserver/refresh", y.useToken)
	routes.HandleFunc("POST "+yggRoot+"/authserver/invalidate", y.useToken)
	routes.HandleFunc("POST "+yggRoot+"/sessionserver/session/minecraft/join", y.join)
	routes.HandleFunc("GET "+yggRoot+"/sessionserver/session/minecraft/hasJoined", y.hasJoined)
	routes.HandleFunc("GET "+yggRoot+"/sessionserver/session/minecraft/profile/{uuid}", y.profile)
	routes.HandleFunc("GET "+yggRoot+"/api/users/profiles/minecraft/{name}", y.lookupName)
	routes.HandleFunc("POST "+yggRoot+"/api/profiles/minecraft", y.lookupBatch)
	for _, prefix := range []string{"/api", "/minecraftservices"} {
		lookup := yggRoot + prefix + "/minecraft/profile/lookup/"
		routes.HandleFunc("GET "+lookup+"name/{name}", y.lookupName)
		routes.HandleFunc("GET "+lookup+"id/{uuid}", y.profile)
		routes.HandleFunc("POST "+lookup+"bulk/byname", y.lookupBatch)
		routes.HandleFunc("POST "+lookup+"bulk/byid", y.lookupBatch)
	}
	routes.HandleFunc("GET "+yggRoot+"/minecraftservices/publickeys", y.publicKeys)
	routes.HandleFunc("POST "+yggRoot+"/minecraftservices/player/certificates", y.certificates)
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Authlib-Injector-API-Location", yggRoot+"/")
		if _, pattern := routes.Handler(r); pattern == "" {
			probe := r.Clone(r.Context())
			for _, method := range []string{"GET", "POST"} {
				probe.Method = method
				if _, match := routes.Handler(probe); match != "" {
					w.Header().Set("Allow", method)
					yggError(w, 405, "Method Not Allowed", "Method not allowed.")
					return
				}
			}
			yggError(w, 404, "Not Found", "Unknown endpoint.")
			return
		}
		routes.ServeHTTP(w, r)
	}
	m.HandleFunc(yggRoot, handler)
	m.HandleFunc(yggRoot+"/", handler)
	return nil
}

func yggError(w http.ResponseWriter, status int, code, message string) {
	respond(w, status, map[string]string{"error": code, "errorMessage": message})
}

func yggInternal(w http.ResponseWriter) {
	yggError(w, 503, "ServiceUnavailableException", "Authentication service unavailable.")
}

func yggInvalid(w http.ResponseWriter) {
	yggError(w, 403, "ForbiddenOperationException", "Invalid token.")
}

// Accept extra launcher fields, but only one complete JSON value.
func yggDecode(w http.ResponseWriter, r *http.Request, dest any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	if d.Decode(dest) != nil || d.Decode(new(any)) != io.EOF {
		yggError(w, 400, "IllegalArgumentException", "Invalid request body.")
		return false
	}
	return true
}

func (y *yggServer) metadata(w http.ResponseWriter, r *http.Request) {
	respond(w, 200, map[string]any{
		"meta": map[string]any{
			"serverName": y.settings().displayName(), "implementationName": productName,
			"links":                   map[string]string{"homepage": y.baseURL + "/", "register": y.baseURL + "/register"},
			"feature.non_email_login": true, "feature.enable_profile_key": true,
			// Registration policy must not strand imported or existing non-ASCII profiles.
			"feature.username_check": false,
		},
		"skinDomains":        []string{y.skinHost},
		"signaturePublickey": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: y.keys.publicDER})),
	})
}

func (y *yggServer) publicKeys(w http.ResponseWriter, r *http.Request) {
	keys := []map[string]string{{"publicKey": base64.StdEncoding.EncodeToString(y.keys.publicDER)}}
	respond(w, 200, map[string]any{"profilePropertyKeys": keys, "playerCertificateKeys": keys, "authenticationKeys": []string{}})
}

func (y *yggServer) certificates(w http.ResponseWriter, r *http.Request) {
	scheme, access, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || access == "" {
		yggError(w, 401, "Unauthorized", "Missing bearer token.")
		return
	}
	u, _, err := y.session(r.Context(), yggTokenKey(access), nil, false)
	if yggSessionFailure(w, err) {
		return
	}
	if err != nil {
		yggError(w, 401, "Unauthorized", "Invalid token.")
		return
	}
	if !y.allow(r.Context(), "ygg:cert:"+u.UUID, 6, time.Minute) {
		yggError(w, 429, "Too Many Requests", "Too many certificates requested.")
		return
	}
	cert, err := y.keys.issueCertificate(u.UUID)
	if err != nil {
		yggInternal(w)
		return
	}
	respond(w, 200, cert)
}
