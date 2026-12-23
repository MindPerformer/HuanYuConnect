package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	altcha "github.com/altcha-org/altcha-lib-go"
	"github.com/redis/go-redis/v9"
)

func TestVerificationOneUse(t *testing.T) {
	addr := os.Getenv("HYC_TEST_REDIS_URL")
	if addr == "" {
		t.Skip("set HYC_TEST_REDIS_URL to an isolated Redis database")
	}
	opts, err := redis.ParseURL(addr)
	if err != nil {
		t.Fatal("invalid test Redis URL")
	}
	a := &App{rdb: redis.NewClient(opts)}
	defer a.rdb.Close()
	a.config.Store(&Settings{Captcha: "altcha", CaptchaLogin: true, CaptchaRegister: true})
	mux := http.NewServeMux()
	if err := a.verificationRoutes(mux); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/v1/challenge", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var c altcha.Challenge
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil {
		t.Fatalf("challenge failed: %d", w.Code)
	}
	solution, err := altcha.SolveChallenge(c.Challenge, c.Salt, altcha.Algorithm(c.Algorithm), int(c.MaxNumber), 0, nil)
	if err != nil || solution == nil {
		t.Fatal("could not solve the issued challenge")
	}
	b, err := json.Marshal(altcha.Payload{Algorithm: c.Algorithm, Challenge: c.Challenge, Salt: c.Salt, Signature: c.Signature, Number: int64(solution.Number)})
	if err != nil {
		t.Fatal(err)
	}
	payload := base64.StdEncoding.EncodeToString(b)
	if a.captchaOK(r, "reset", "") || a.captchaOK(r, "register", "") {
		t.Fatal("scene policy was not enforced")
	}
	results := make(chan bool, 2)
	for _, scene := range []string{"login", "register"} {
		go func() { results <- a.captchaOK(r, scene, payload) }()
	}
	if <-results == <-results {
		t.Fatal("exactly one simultaneous submission should succeed")
	}
}
