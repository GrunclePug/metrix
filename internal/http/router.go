package http

import (
	"io/fs"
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
}

// NewServer initializes the server and registers application routes.
func NewServer(store *db.Store, reg *provider.Registry, writeMode bool) *Server {
	s := &Server{
		mux:       http.NewServeMux(),
		db:        store,
		registry:  reg,
		writeMode: writeMode,
	}

	s.routes()
	return s
}

func (s *Server) isWriteMode(r *http.Request) bool {
	if s.writeMode {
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
			http.Error(w, "Forbidden: Server is running in read-only mode. Start with -write flag or append ?mode=edit to enable modifications.", http.StatusForbidden)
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

	// --- Dashboard Management ---
	s.mux.HandleFunc("/", s.handleIndex())                                      // List all dashboards
	s.mux.HandleFunc("/d/view/", s.handleDashboardView())                       // View specific dashboard
	s.mux.HandleFunc("/d/create", s.requireWriteMode(s.handleDashboardCreate()))  // GET (form) / POST (action)
	s.mux.HandleFunc("/d/edit/", s.requireWriteMode(s.handleDashboardEdit()))     // GET (form) / POST (update)
	s.mux.HandleFunc("/d/delete/", s.requireWriteMode(s.handleDashboardDelete())) // POST/DELETE action

	// --- Datasource Management ---
	s.mux.HandleFunc("/datasources", s.requireWriteMode(s.handleDatasources()))
	s.mux.HandleFunc("/datasources/create", s.requireWriteMode(s.handleDatasourceCreate()))
	s.mux.HandleFunc("/datasources/edit/", s.requireWriteMode(s.handleDatasourceEdit()))
	s.mux.HandleFunc("/datasources/delete", s.requireWriteMode(s.handleDatasourceDelete()))

	// --- Node Management (The "Node Form") ---
	s.mux.HandleFunc("/n/create", s.requireWriteMode(s.handleNodeCreate()))  // GET (form) / POST (action)
	s.mux.HandleFunc("/n/edit/", s.requireWriteMode(s.handleNodeEdit()))     // GET (form) / POST (update)
	s.mux.HandleFunc("/n/delete/", s.requireWriteMode(s.handleNodeDelete())) // POST/DELETE action

	// --- Live Telemetry & Grid Actions ---
	// HTMX hits these for real-time updates and drag-and-drop state
	s.mux.HandleFunc("/api/node/data/", s.handleNodeData()) // Returns partial HTML for a tile
	s.mux.HandleFunc("/api/node/move", s.requireWriteMode(s.handleNodeMove()))  // Updates X, Y, W, H in SQLite
	s.mux.HandleFunc("/api/webhook/", s.handleIncomingWebhook()) // Incoming Webhook POST endpoint (always public for API push)
}

// Start launches the http.Server with sane timeouts.
func (s *Server) Start(addr string) error {
	srv := &http.Server{
		Addr:         addr,
		Handler:      s.mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	return srv.ListenAndServe()
}
