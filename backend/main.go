package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
)

//go:embed sql/*.sql
var schema embed.FS

type App struct {
	db                           *sql.DB
	rdb                          *redis.Client
	dataDir, baseURL, textureURL string
	trustProxy                   bool
	configMu                     sync.Mutex
	config                       atomic.Pointer[Settings]
	skinBackends                 map[string]*skinStore
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func token() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func digest(v string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(v))) }
func respond(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if status != 204 {
		json.NewEncoder(w).Encode(data)
	}
}
func fail(w http.ResponseWriter, status int, code string) {
	respond(w, status, map[string]string{"error": code})
}
func decode(w http.ResponseWriter, r *http.Request, dest any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if dec.Decode(dest) != nil || dec.Decode(new(any)) != io.EOF {
		fail(w, 400, "invalid_request")
		return false
	}
	return true
}
func (a *App) ip(r *http.Request) string {
	if a.trustProxy {
		if ip := net.ParseIP(r.Header.Get("X-Real-IP")); ip != nil {
			return ip.String()
		}
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}
func (a *App) allow(ctx context.Context, key string, n int, window time.Duration) bool {
	k := "limit:" + digest(key)
	p := a.rdb.TxPipeline()
	count := p.Incr(ctx, k)
	p.ExpireNX(ctx, k, window)
	_, err := p.Exec(ctx)
	return err == nil && count.Val() <= int64(n)
}
func (a *App) migrate(ctx context.Context) error {
	conn, err := a.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var locked int
	if err = conn.QueryRowContext(ctx, "SELECT GET_LOCK('huanyu-migrate',30)").Scan(&locked); err != nil || locked != 1 {
		return fmt.Errorf("migration lock: %v", err)
	}
	defer conn.ExecContext(ctx, "SELECT RELEASE_LOCK('huanyu-migrate')")
	if _, err = conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_versions (file VARCHAR(128) PRIMARY KEY)`); err != nil {
		return err
	}
	files, _ := schema.ReadDir("sql")
	for _, f := range files {
		var done bool
		if err = conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM schema_versions WHERE file=?)", f.Name()).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		body, err := schema.ReadFile("sql/" + f.Name())
		if err != nil {
			return err
		}
		if _, err = conn.ExecContext(ctx, string(body)); err != nil {
			return fmt.Errorf("%s: %w", f.Name(), err)
		}
		if _, err = conn.ExecContext(ctx, "INSERT INTO schema_versions VALUES(?)", f.Name()); err != nil {
			return err
		}
	}
	return nil
}
func (a *App) bootstrap(reset bool) error {
	var exists bool
	if err := a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM accounts WHERE is_root=1)").Scan(&exists); err != nil {
		return err
	}
	if exists && !reset {
		return nil
	}
	password := token()[:24]
	hash := hashPassword(password)
	if exists {
		_, err := a.db.Exec("UPDATE accounts SET password_hash=?,must_change=1,mfa_secret='',version=version+1 WHERE is_root=1", hash)
		if err != nil {
			return err
		}
	} else {
		result, err := a.db.Exec("INSERT IGNORE INTO accounts(username,is_root,password_hash,must_change) VALUES('@root',1,?,1)", hash)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return nil
		}
	}
	fmt.Printf("HuanYu Connect | @root temporary password (change immediately): %s\n", password)
	return nil
}
func (a *App) routes() (http.Handler, error) {
	m := http.NewServeMux()
	m.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if a.db.PingContext(ctx) != nil || a.rdb.Ping(ctx).Err() != nil {
			fail(w, 503, "unavailable")
			return
		}
		respond(w, 200, map[string]bool{"ok": true})
	})
	a.accountRoutes(m)
	a.adminRoutes(m)
	for _, setup := range []func(*http.ServeMux) error{a.verificationRoutes, a.skinRoutes, a.migrationRoutes, a.yggRoutes} {
		if err := setup(m); err != nil {
			return nil, err
		}
	}
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if strings.HasPrefix(r.URL.Path, "/api/v1/") && r.Method != "GET" && r.Method != "HEAD" && r.URL.Path != "/api/v1/challenge" && r.URL.Path != "/api/v1/challenge/verify" && r.Header.Get("X-HYC") != "1" {
			fail(w, 403, "csrf")
			return
		}
		m.ServeHTTP(w, r)
	})), nil
}
func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = env("HYC_MYSQL_ADDR", "127.0.0.1:3306")
	cfg.User = env("HYC_MYSQL_USER", "huanyu")
	cfg.Passwd = os.Getenv("HYC_MYSQL_PASSWORD")
	cfg.DBName = env("HYC_MYSQL_DATABASE", "huanyu")
	cfg.ParseTime = true
	cfg.MultiStatements = true
	cfg.Timeout = 5 * time.Second
	cfg.Params = map[string]string{"time_zone": "'+00:00'"}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return err
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	db.SetMaxOpenConns(40)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)
	a := &App{db: db, dataDir: env("HYC_DATA_DIR", "data"), baseURL: strings.TrimRight(env("HYC_BASE_URL", "http://localhost:8080"), "/"), trustProxy: os.Getenv("HYC_TRUST_PROXY") == "true"}
	a.textureURL = strings.TrimRight(env("HYC_TEXTURE_URL", a.baseURL), "/")
	for _, s := range []string{a.baseURL, a.textureURL} {
		u, e := url.Parse(s)
		if e != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("invalid public origin")
		}
	}
	if err = os.MkdirAll(a.dataDir, 0700); err != nil {
		return err
	}
	if err = a.migrate(ctx); err != nil {
		return err
	}
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "reset-root" {
			return fmt.Errorf("usage: huanyu [reset-root]")
		}
		return a.bootstrap(true)
	}
	opts, err := redis.ParseURL(env("HYC_REDIS_URL", "redis://127.0.0.1:6379/0"))
	if err != nil {
		return fmt.Errorf("invalid Redis URL")
	}
	a.rdb = redis.NewClient(opts)
	defer a.rdb.Close()
	if err = a.rdb.Ping(ctx).Err(); err != nil {
		return err
	}
	if err = a.loadSettings(); err != nil {
		return err
	}
	if err = a.bootstrap(false); err != nil {
		return err
	}
	h, err := a.routes()
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: env("HYC_LISTEN", ":8080"), Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 2 * time.Minute, IdleTimeout: time.Minute}
	result := make(chan error, 1)
	go func() { result <- srv.ListenAndServe() }()
	log.Printf("HuanYu Connect listening on %s", srv.Addr)
	// Drain in-flight requests before closing Redis and MySQL.
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
