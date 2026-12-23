package main

import (
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

type yggProfile struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Properties []yggProperty `json:"properties,omitempty"`
}

type yggProperty struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Signature string `json:"signature,omitempty"`
}

func yggUUID(value string) string {
	if len(value) != 32 && len(value) != 36 {
		return ""
	}
	id, err := uuid.Parse(value)
	if err != nil {
		return ""
	}
	return hex.EncodeToString(id[:])
}

// Public profile lookups only recognize current names, never web login aliases.
const yggAccountFilter = " FROM accounts WHERE is_root=0 AND uuid IS NOT NULL AND "

func (y *yggServer) lookupName(w http.ResponseWriter, r *http.Request) {
	var p yggProfile
	err := y.db.QueryRowContext(r.Context(), "SELECT uuid,username"+yggAccountFilter+"username=?", r.PathValue("name")).Scan(&p.ID, &p.Name)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(204)
		return
	}
	if err != nil {
		yggInternal(w)
		return
	}
	respond(w, 200, p)
}

func (y *yggServer) lookupBatch(w http.ResponseWriter, r *http.Request) {
	var values []string
	if !yggDecode(w, r, &values) {
		return
	}
	if values == nil || len(values) > 5 {
		yggError(w, 400, "IllegalArgumentException", "Expected an array with at most 5 profiles.")
		return
	}
	profiles := make([]yggProfile, 0, len(values))
	if len(values) == 0 {
		respond(w, 200, profiles)
		return
	}
	column := "username"
	if strings.HasSuffix(r.URL.Path, "/byid") {
		column = "uuid"
	}
	args := make([]any, len(values))
	for i, value := range values {
		if column == "uuid" {
			value = yggUUID(value)
		}
		args[i] = value
	}
	params := "?" + strings.Repeat(",?", len(args)-1)
	rows, err := y.db.QueryContext(r.Context(), "SELECT uuid,username"+yggAccountFilter+column+" IN ("+params+")", args...)
	if err != nil {
		yggInternal(w)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var p yggProfile
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			yggInternal(w)
			return
		}
		profiles = append(profiles, p)
	}
	if rows.Err() != nil {
		yggInternal(w)
		return
	}
	respond(w, 200, profiles)
}

func (y *yggServer) profile(w http.ResponseWriter, r *http.Request) {
	var u User
	id := yggUUID(r.PathValue("uuid"))
	if id == "" {
		w.WriteHeader(204)
		return
	}
	err := y.db.QueryRowContext(r.Context(), "SELECT uuid,username,skin,model"+yggAccountFilter+"uuid=?", id).Scan(&u.UUID, &u.Username, &u.Skin, &u.Model)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(204)
		return
	}
	if err != nil {
		yggInternal(w)
		return
	}
	if strings.Contains(r.URL.Path, "/lookup/") {
		respond(w, 200, yggProfile{ID: u.UUID, Name: u.Username})
		return
	}
	y.writeProfile(w, &u, r.URL.Query().Get("unsigned") == "false")
}

func (y *yggServer) writeProfile(w http.ResponseWriter, u *User, signed bool) {
	textures := map[string]any{}
	if u.Skin != "" {
		skin := map[string]any{"url": y.textureURL + "/textures/" + u.Skin}
		if u.Model == "slim" {
			skin["metadata"] = map[string]string{"model": "slim"}
		}
		textures["SKIN"] = skin
	}
	data, err := json.Marshal(map[string]any{
		"timestamp": time.Now().UnixMilli(), "profileId": u.UUID, "profileName": u.Username, "textures": textures,
	})
	if err != nil {
		yggInternal(w)
		return
	}
	// Uploads are web-only. Omitting uploadableTextures advertises no launcher uploads.
	prop := yggProperty{Name: "textures", Value: base64.StdEncoding.EncodeToString(data)}
	if signed {
		prop.Signature, err = y.keys.sign([]byte(prop.Value))
		if err != nil {
			yggInternal(w)
			return
		}
	}
	respond(w, 200, yggProfile{ID: u.UUID, Name: u.Username, Properties: []yggProperty{prop}})
}
