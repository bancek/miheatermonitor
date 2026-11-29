// Package web serves the authenticated dashboard, settings, chart API, and log
// pages.
package web

import (
	"context"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bancek/miheatermonitor/internal/credentials"
	"github.com/bancek/miheatermonitor/internal/logging"
	"github.com/bancek/miheatermonitor/internal/store"
	"github.com/bancek/miheatermonitor/xiaomi"
)

// Store is the persistence surface used by the web layer.
type Store interface {
	Devices(ctx context.Context) ([]xiaomi.Device, error)
	LatestMeasurements(ctx context.Context) (map[string]store.Measurement, error)
	CollectorStatus(ctx context.Context) (store.CollectorStatus, error)
	History(ctx context.Context, did string, from, to time.Time, interval time.Duration) ([]store.HistoryPoint, error)
	LoadCredentials(ctx context.Context, cipher *credentials.Cipher) (credentials.Credentials, error)
	SaveCredentials(ctx context.Context, cipher *credentials.Cipher, value credentials.Credentials) error
	LogsAfter(ctx context.Context, after int64, limit int) ([]logging.Entry, error)
	LogsLatest(ctx context.Context, limit int) ([]logging.Entry, error)
	Ping(ctx context.Context) error
}

// Config contains web-specific settings derived from the application config.
type Config struct {
	CookieSecure     bool
	SessionTTL       time.Duration
	PasswordHash     string
	SessionSecret    string
	LoginMaxAttempts int
	LoginWindow      time.Duration
	TrustForwarded   bool
	XiaomiTimeout    time.Duration
}

// Server holds the web dependencies and parsed templates.
type Server struct {
	config   Config
	store    Store
	client   *xiaomi.Client
	trigger  func()
	cipher   *credentials.Cipher
	logger   *slog.Logger
	auth     *Auth
	tmpl     *template.Template
	staticFS fs.FS
}

// New parses embedded templates and wires the web dependencies.
func New(config Config, store Store, client *xiaomi.Client, trigger func(), cipher *credentials.Cipher, logger *slog.Logger) (*Server, error) {
	tmpl, err := template.ParseFS(assets, "templates/*.html")
	if err != nil {
		return nil, err
	}
	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	return &Server{
		config:   config,
		store:    store,
		client:   client,
		trigger:  trigger,
		cipher:   cipher,
		logger:   logger,
		auth:     NewAuth(config.PasswordHash, config.SessionSecret, config.SessionTTL, config.CookieSecure, config.LoginMaxAttempts, config.LoginWindow),
		tmpl:     tmpl,
		staticFS: staticFS,
	}, nil
}

// Handler returns the full authenticated route tree.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("POST /logout", s.handleLogout)
	mux.HandleFunc("GET /", s.handleDashboard)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /logs", s.handleLogsPage)
	mux.HandleFunc("GET /settings/xiaomi", s.handleSettings)
	mux.HandleFunc("POST /settings/xiaomi", s.handleSaveSettings)
	mux.HandleFunc("GET /api/heaters", s.handleHeaters)
	mux.HandleFunc("GET /api/heaters/{did}/history", s.handleHistory)
	mux.HandleFunc("GET /api/system/status", s.handleSystemStatus)
	mux.HandleFunc("GET /api/logs", s.handleLogsAPI)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(s.staticFS))))
	return s.authMiddleware(mux)
}

type sessionContextKey struct{}

func sessionFromContext(ctx context.Context) sessionData {
	value, _ := ctx.Value(sessionContextKey{}).(sessionData)
	return value
}

// authMiddleware renders the login form in place for unauthenticated HTML
// GETs and returns 401 for API or non-GET requests.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isPublic(r) {
			next.ServeHTTP(w, r)
			return
		}
		if session, ok := s.auth.Session(r); ok {
			ctx := context.WithValue(r.Context(), sessionContextKey{}, session)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		if wantsJSON(r) {
			jsonError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		s.renderLogin(w, r, http.StatusUnauthorized, "", safeNext(r.URL.RequestURI()))
	})
}

func (s *Server) isPublic(r *http.Request) bool {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/health":
		return true
	case r.Method == http.MethodPost && r.URL.Path == "/login":
		return true
	case r.Method == http.MethodGet && r.URL.Path == "/favicon.ico":
		return true
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/static/"):
		return true
	default:
		return false
	}
}

func wantsJSON(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		s.logger.Error("render template", "template", name, "error", err)
	}
}

type loginPage struct {
	Error string
	Next  string
	CSRF  string
}

func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request, status int, message, next string) {
	csrf, err := s.auth.NewLoginCSRF(w)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.render(w, status, "login.html", loginPage{
		Error: message,
		Next:  next,
		CSRF:  csrf,
	})
}
