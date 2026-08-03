package httpapi

import (
	"log/slog"
	"net/http"
	"os"
	"strings"

	"cotuongx/internal/config"
)

// Routes builds the fully-wired handler, middleware included.
//
// Patterns use the method-and-wildcard syntax of Go's ServeMux, so routing is
// declarative and a mismatched method returns 405 automatically.
func (s *Server) Routes(cfg config.Config, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	// Pages
	mux.HandleFunc("GET /{$}", s.handleHome)
	mux.HandleFunc("GET /view", s.servePage("index.html"))
	mux.HandleFunc("GET /sessions", s.servePage("sessions.html"))

	// The board simulator stands in for the physical board. It is a development
	// tool, so it can be switched off rather than being exposed on a public host.
	if cfg.EnableSimulator {
		mux.HandleFunc("GET /simulator", s.servePage("simulator.html"))
	}

	// Operations
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	// Session collection
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	mux.HandleFunc("POST /api/sessions", s.handleCreateSession)

	// Single session
	mux.HandleFunc("GET /api/sessions/{id}", s.handleGetSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.handleDeleteSession)
	mux.HandleFunc("POST /api/sessions/{id}/reset", s.handleReset)
	mux.HandleFunc("POST /api/sessions/{id}/moves", s.handleMove)
	mux.HandleFunc("POST /api/sessions/{id}/hardware", s.handleHardware)
	mux.HandleFunc("POST /api/sessions/{id}/ai-move", s.handleAIMove)
	mux.HandleFunc("POST /api/sessions/{id}/resign", s.handleResign)
	mux.HandleFunc("POST /api/sessions/{id}/config", s.handleConfig)
	mux.HandleFunc("GET /api/sessions/{id}/legal-moves", s.handleLegalMoves)
	mux.HandleFunc("GET /api/sessions/{id}/events", s.handleEvents)

	// Static assets
	mux.Handle("GET /static/", http.StripPrefix("/static/", staticHandler(s.StaticDir)))

	return Chain(mux,
		Recover(log),
		AccessLog(log),
		SecurityHeaders,
		CORS(cfg.AllowedOrigins),
		RateLimit(cfg.RateLimit, cfg.RateBurst),
	)
}

// staticHandler serves the web assets without exposing directory listings — the
// stdlib FileServer renders an index page for any directory, which leaks the
// deployment's file layout.
func staticHandler(dir string) http.Handler {
	fs := http.FileServer(noDirFS{http.Dir(dir)})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
		fs.ServeHTTP(w, r)
	})
}

type noDirFS struct{ fs http.FileSystem }

func (n noDirFS) Open(name string) (http.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}
