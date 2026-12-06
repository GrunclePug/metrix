package http

import (
	"context"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/grunclepug/metrix/internal/db"
	"github.com/grunclepug/metrix/internal/provider"
	"github.com/grunclepug/metrix/internal/web"
)

// Server coordinates the database, data provider, and HTTP routing.
type Server struct {
	mux       *http.ServeMux
	db        *db.Store
	registry  *provider.Registry
	writeMode bool

	pages      map[string]*template.Template
	components map[string]*template.Template
}

// NewServer initializes the server and registers application routes.
func NewServer(store *db.Store, reg *provider.Registry, writeMode bool) (*Server, error) {
	s := &Server{
		mux:       http.NewServeMux(),
		db:        store,
		registry:  reg,
		writeMode: writeMode,
	}

	if err := s.loadTemplates(); err != nil {
		return nil, err
	}
	s.routes()
	return s, nil
}

func (s *Server) isWriteMode(r *http.Request) bool {
	if s.writeMode {
		return true
	}
	if cookie, err := r.Cookie("metrix_write_mode"); err == nil && cookie.Value == "true" {
		return true
	}
	if r.URL.Query().Get("mode") == "edit" {
		return true
	}
	if currentURL := r.Header.Get("HX-Current-URL"); currentURL != "" {
		if strings.Contains(currentURL, "mode=edit") || strings.Contains(currentURL, "mode%3Dedit") {
			return true
		}
	}
	if referer := r.Referer(); referer != "" {
		if strings.Contains(referer, "mode=edit") || strings.Contains(referer, "mode%3Dedit") {
			return true
		}
	}
	return false
}

// requireWriteMode blocks write actions when the server is in read-only mode.
func (s *Server) requireWriteMode(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isWriteMode(r) {
			http.Error(w, "Forbidden: Server is running in read-only mode. Go to /admin or start with -write flag to enable modifications.", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *Server) routes() {
	// Static Assets
	staticFS, err := fs.Sub(web.FS, "static")
	if err != nil {
		panic(err)
	}
	s.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))

	// --- Admin / Write Mode ---
	s.mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     "metrix_write_mode",
			Value:    "true",
			Path:     "/",
			HttpOnly: true,
			Expires:  time.Now().Add(365 * 24 * time.Hour), // 1 year
		})
		http.Redirect(w, r, "/", http.StatusFound)
	})
	s.mux.HandleFunc("/admin/exit", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     "metrix_write_mode",
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			MaxAge:   -1,
		})
		http.Redirect(w, r, "/", http.StatusFound)
	})

	// --- Dashboard Management ---
	s.mux.HandleFunc("/", s.handleIndex())                                        // List all dashboards
	s.mux.HandleFunc("/d/view/", s.handleDashboardView())                         // View specific dashboard
	s.mux.HandleFunc("/d/create", s.requireWriteMode(s.handleDashboardCreate()))  // GET (form) / POST (action)
	s.mux.HandleFunc("/d/edit/", s.requireWriteMode(s.handleDashboardEdit()))     // GET (form) / POST (update)
	s.mux.HandleFunc("/d/delete/", s.requireWriteMode(s.handleDashboardDelete())) // POST/DELETE action
	s.mux.HandleFunc("/d/clone", s.requireWriteMode(s.handleDashboardClone()))
	s.mux.HandleFunc("/d/export", s.requireWriteMode(s.handleDashboardExport()))
	s.mux.HandleFunc("/d/import", s.requireWriteMode(s.handleDashboardImport()))
	s.mux.HandleFunc("/d/move-up", s.requireWriteMode(s.handleDashboardMoveUp()))
	s.mux.HandleFunc("/d/move-down", s.requireWriteMode(s.handleDashboardMoveDown()))
	s.mux.HandleFunc("/d/move-group", s.requireWriteMode(s.handleDashboardMoveGroup()))

	// --- Dashboard Groups ---
	s.mux.HandleFunc("/d/group/create", s.requireWriteMode(s.handleGroupCreate()))
	s.mux.HandleFunc("/d/group/delete", s.requireWriteMode(s.handleGroupDelete()))
	s.mux.HandleFunc("/d/group/rename", s.requireWriteMode(s.handleGroupRename()))
	s.mux.HandleFunc("/d/group/move-up", s.requireWriteMode(s.handleGroupMoveUp()))
	s.mux.HandleFunc("/d/group/move-down", s.requireWriteMode(s.handleGroupMoveDown()))

	// --- Datasource Management ---
	s.mux.HandleFunc("/datasources", s.requireWriteMode(s.handleDatasources()))
	s.mux.HandleFunc("/datasources/create", s.requireWriteMode(s.handleDatasourceCreate()))
	s.mux.HandleFunc("/datasources/edit/", s.requireWriteMode(s.handleDatasourceEdit()))
	s.mux.HandleFunc("/datasources/delete", s.requireWriteMode(s.handleDatasourceDelete()))

	// --- Node Management (The "Node Form") ---
	s.mux.HandleFunc("/n/create", s.requireWriteMode(s.handleNodeCreate())) // GET (form) / POST (action)
	s.mux.HandleFunc("/n/edit/", s.requireWriteMode(s.handleNodeEdit()))    // GET (form) / POST (update)
	s.mux.HandleFunc("POST /n/delete", s.requireWriteMode(s.handleNodeDelete()))
	s.mux.HandleFunc("POST /n/delete/", s.requireWriteMode(s.handleNodeDelete())) // older spelling

	// --- Live Telemetry & Grid Actions ---
	// HTMX hits these for real-time updates and drag-and-drop state
	s.mux.HandleFunc("/api/node/data/", s.handleNodeData())                    // Returns partial HTML for a tile
	s.mux.HandleFunc("/api/node/move", s.requireWriteMode(s.handleNodeMove())) // Updates X, Y, W, H in SQLite
	s.mux.HandleFunc("/api/webhook/", s.handleIncomingWebhook())               // Incoming Webhook POST endpoint (always public for API push)
}

// shutdownTimeout is how long in-flight requests get to finish on shutdown.
const shutdownTimeout = 10 * time.Second

// Run serves HTTP on addr until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context, addr string) error {
	srv := &http.Server{
		Addr:         addr,
		Handler:      logRequests(s.mux),
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	slog.Info("shutting down", "timeout", shutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errCh; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// logRequests logs each request at debug level.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slog.Default().Enabled(r.Context(), slog.LevelDebug) {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		next.ServeHTTP(w, r)
		slog.Debug("request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(start))
	})
}
