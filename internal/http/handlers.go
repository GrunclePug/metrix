package http

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grunclepug/metrix/internal/model"
	"github.com/grunclepug/metrix/internal/provider"
	"github.com/grunclepug/metrix/internal/util"
	"github.com/grunclepug/metrix/internal/web"
)

const (
	// nodeDataTimeout bounds a single tile refresh; it must stay below the server's WriteTimeout.
	nodeDataTimeout = 8 * time.Second
	// maxWebhookBytes caps the size of an incoming webhook payload.
	maxWebhookBytes = 1 << 20
	// maxNodeJSONBytes caps the size of a node create/edit request body.
	maxNodeJSONBytes = 1 << 20
)

// handleIndex renders the list of all available dashboards.
func (s *Server) handleIndex() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		groups, err := s.db.GetAllDashboardGroups()
		if err != nil {
			serverError(w, r, err)
			return
		}
		dashboards, err := s.db.GetAllDashboards()
		if err != nil {
			serverError(w, r, err)
			return
		}

		// Group dashboards
		groupMap := make(map[int][]model.Dashboard)
		var ungrouped []model.Dashboard

		for _, d := range dashboards {
			if d.GroupID > 0 {
				groupMap[d.GroupID] = append(groupMap[d.GroupID], d)
			} else {
				ungrouped = append(ungrouped, d)
			}
		}

		activeGroups := make([]model.DashboardGroup, 0, len(groups))
		for _, g := range groups {
			g.Dashboards = groupMap[g.ID]
			activeGroups = append(activeGroups, g)
		}

		s.render(w, r, "index.html", map[string]interface{}{
			"Groups":    activeGroups,
			"Ungrouped": ungrouped,
			"AllGroups": groups,
		})
	}
}

// handleDashboardCreate manages the creation of new dashboard containers.
func (s *Server) handleDashboardCreate() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.renderComponent(w, "dashboard_form.html", nil)
			return
		}

		dash := model.Dashboard{
			Name:            r.FormValue("name"),
			Slug:            r.FormValue("slug"),
			RefreshInterval: 30, // Default
		}

		if err := s.db.CreateDashboard(dash); err != nil {
			serverError(w, r, err)
			return
		}

		// HTMX redirect to the new dashboard
		w.Header().Set("HX-Redirect", "/d/view/"+dash.Slug)
	}
}

// handleDashboardEdit manages updating dashboard settings.
func (s *Server) handleDashboardEdit() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "/d/edit/")
		if err != nil {
			http.Error(w, "Invalid dashboard id", http.StatusBadRequest)
			return
		}

		if r.Method == http.MethodGet {
			dash, err := s.db.GetDashboardByID(id)
			if err != nil {
				lookupError(w, r, "Dashboard not found", err)
				return
			}
			s.renderComponent(w, "dashboard_form.html", dash)
			return
		}

		dash := model.Dashboard{
			ID:              id,
			Name:            r.FormValue("name"),
			Slug:            r.FormValue("slug"),
			RefreshInterval: 30,
		}

		if err := s.db.UpdateDashboard(dash); err != nil {
			serverError(w, r, err)
			return
		}
		w.Header().Set("HX-Redirect", "/d/view/"+dash.Slug)
	}
}

func (s *Server) handleDashboardDelete() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid dashboard id", http.StatusBadRequest)
			return
		}
		if err := s.db.DeleteDashboard(id); err != nil {
			serverError(w, r, err)
			return
		}
		redirectURL := "/"
		if s.isWriteMode(r) {
			redirectURL = "/?mode=edit"
		}
		w.Header().Set("HX-Redirect", redirectURL)
	}
}

// handleDatasources renders the list of configured datasources.
func (s *Server) handleDatasources() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := s.db.GetAllDatasources()
		if err != nil {
			serverError(w, r, err)
			return
		}
		s.render(w, r, "datasources.html", map[string]interface{}{
			"Datasources": list,
		})
	}
}

// handleDatasourceCreate manages creating new datasources.
func (s *Server) handleDatasourceCreate() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.renderComponent(w, "datasource_form.html", nil)
			return
		}

		ds := model.Datasource{
			Name: r.FormValue("name"),
			Type: r.FormValue("type"),
			DSN:  r.FormValue("dsn"),
		}

		if err := s.db.CreateDatasource(ds); err != nil {
			serverError(w, r, err)
			return
		}

		w.Header().Set("HX-Redirect", "/datasources")
	}
}

// handleDatasourceEdit manages updating datasource settings.
func (s *Server) handleDatasourceEdit() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "/datasources/edit/")
		if err != nil {
			http.Error(w, "Invalid datasource id", http.StatusBadRequest)
			return
		}

		if r.Method == http.MethodGet {
			ds, err := s.db.GetDatasourceByID(id)
			if err != nil {
				lookupError(w, r, "Datasource not found", err)
				return
			}
			s.renderComponent(w, "datasource_form.html", ds)
			return
		}

		ds := model.Datasource{
			ID:   id,
			Name: r.FormValue("name"),
			Type: r.FormValue("type"),
			DSN:  r.FormValue("dsn"),
		}

		if err := s.db.UpdateDatasource(ds); err != nil {
			serverError(w, r, err)
			return
		}

		// Evict from registry cache
		s.registry.Remove(id)

		w.Header().Set("HX-Redirect", "/datasources")
	}
}

// handleDatasourceDelete removes a datasource.
func (s *Server) handleDatasourceDelete() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid datasource id", http.StatusBadRequest)
			return
		}
		if err := s.db.DeleteDatasource(id); err != nil {
			serverError(w, r, err)
			return
		}

		// Evict from registry cache
		s.registry.Remove(id)

		w.Header().Set("HX-Redirect", "/datasources")
	}
}

// handleNodeCreate adds a new telemetry tile to a dashboard.
func (s *Server) handleNodeCreate() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			dashID, err := strconv.Atoi(r.URL.Query().Get("dashboard_id"))
			if err != nil {
				http.Error(w, "Invalid dashboard id", http.StatusBadRequest)
				return
			}
			datasources, err := s.db.GetAllDatasources()
			if err != nil {
				serverError(w, r, err)
				return
			}
			s.renderComponent(w, "node_form.html", map[string]interface{}{
				"DashboardID": dashID,
				"Datasources": datasources,
			})
			return
		}

		var node model.Node
		r.Body = http.MaxBytesReader(w, r.Body, maxNodeJSONBytes)
		if err := json.NewDecoder(r.Body).Decode(&node); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		node.W = 48
		node.H = 24

		if err := s.db.CreateNode(node); err != nil {
			serverError(w, r, err)
			return
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

// handleNodeEdit updates existing node configuration and rules.
func (s *Server) handleNodeEdit() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "/n/edit/")
		if err != nil {
			http.Error(w, "Invalid node id", http.StatusBadRequest)
			return
		}

		if r.Method == http.MethodGet {
			node, err := s.db.GetNodeByID(id)
			if err != nil {
				lookupError(w, r, "Node not found", err)
				return
			}
			datasources, err := s.db.GetAllDatasources()
			if err != nil {
				serverError(w, r, err)
				return
			}
			s.renderComponent(w, "node_form.html", map[string]interface{}{
				"Node":        node,
				"Datasources": datasources,
			})
			return
		}

		var node model.Node
		r.Body = http.MaxBytesReader(w, r.Body, maxNodeJSONBytes)
		if err := json.NewDecoder(r.Body).Decode(&node); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		node.ID = id

		if err := s.db.UpdateNode(node); err != nil {
			serverError(w, r, err)
			return
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

// handleNodeDelete removes a single tile.
func (s *Server) handleNodeDelete() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid node id", http.StatusBadRequest)
			return
		}
		if err := s.db.DeleteNode(id); err != nil {
			serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

// handleDashboardView renders the main grid for a specific dashboard.
func (s *Server) handleDashboardView() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := strings.TrimPrefix(r.URL.Path, "/d/view/")
		dash, err := s.db.GetDashboardBySlug(slug)
		if err != nil {
			lookupError(w, r, "Dashboard not found", err)
			return
		}

		nodes, err := s.db.GetNodesByDashboard(dash.ID)
		if err != nil {
			serverError(w, r, err)
			return
		}

		data := map[string]interface{}{
			"Dashboard": dash,
			"Nodes":     nodes,
		}
		s.render(w, r, "dashboard.html", data)
	}
}

// QueryResultGroup pairs a node query with the rows it returned.
type QueryResultGroup struct {
	Query   model.NodeQuery
	Results []provider.Result
}

// handleNodeData is the heart of the HTMX telemetry loop.
// It fetches live data, evaluates rules, and returns a single component.
func (s *Server) handleNodeData() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nodeID, err := pathID(r, "/api/node/data/")
		if err != nil {
			s.renderComponent(w, "node_error.html", "Node not found")
			return
		}

		node, err := s.db.GetNodeByID(nodeID)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				slog.Error("load node", "node", nodeID, "err", err)
			}
			s.renderComponent(w, "node_error.html", "Node not found")
			return
		}

		if node.DatasourceID <= 0 {
			s.renderComponent(w, "node_error.html", "No datasource assigned to this node. Edit settings to select one.")
			return
		}

		ds, err := s.db.GetDatasourceByID(node.DatasourceID)
		if err != nil {
			s.renderComponent(w, "node_error.html", fmt.Sprintf("Datasource not found: %v", err))
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), nodeDataTimeout)
		defer cancel()

		p, err := s.registry.Get(ctx, ds.ID, ds.Type, ds.DSN, func() (string, error) {
			return s.db.GetWebhookPayload(ds.ID)
		})
		if err != nil {
			s.renderComponent(w, "node_error.html", fmt.Sprintf("Failed to initialize provider: %v", err))
			return
		}

		// Run queries concurrently.
		queryGroups := make([]QueryResultGroup, len(node.Queries))
		queryErrs := make([]error, len(node.Queries))
		var wg sync.WaitGroup
		for i, q := range node.Queries {
			wg.Go(func() {
				res, err := p.Fetch(ctx, q.Query)
				queryGroups[i] = QueryResultGroup{q, res}
				queryErrs[i] = err
			})
		}
		wg.Wait()

		for _, err := range queryErrs {
			if err != nil {
				s.renderComponent(w, "node_error.html", fmt.Sprintf("Query failed: %v", err))
				return
			}
		}

		payload := struct {
			Node        model.Node
			QueryGroups []QueryResultGroup
		}{node, queryGroups}

		s.renderComponent(w, "node_content.html", payload)
	}
}

// handleNodeMove updates the grid coordinates via HTMX drag/drop.
func (s *Server) handleNodeMove() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var vals [6]int
		for i, key := range []string{"id", "x", "y", "w", "h", "weight"} {
			v, err := formInt(r, key)
			if err != nil {
				http.Error(w, "Invalid value for "+key, http.StatusBadRequest)
				return
			}
			vals[i] = v
		}
		id, x, y, wVal, hVal, weight := vals[0], vals[1], vals[2], vals[3], vals[4], vals[5]

		if x < 1 {
			x = 1
		}
		if y < 1 {
			y = 1
		}

		if err := s.db.UpdateNodePosition(id, x, y, wVal, hVal, weight); err != nil {
			serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleIncomingWebhook processes incoming POST requests and stores their payloads.
func (s *Server) handleIncomingWebhook() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(r.URL.Path, "/api/webhook/")
		ds, err := s.db.GetDatasourceByName(name)
		if err != nil {
			http.Error(w, "Webhook datasource not found", http.StatusNotFound)
			return
		}

		if ds.Type != "webhook" {
			http.Error(w, "Datasource is not configured as a webhook", http.StatusBadRequest)
			return
		}

		// Optional secret token check
		if ds.DSN != "" {
			token := r.Header.Get("X-Webhook-Token")
			if token == "" {
				token = r.URL.Query().Get("token")
			}
			if subtle.ConstantTimeCompare([]byte(token), []byte(ds.DSN)) != 1 {
				http.Error(w, "Unauthorized: Invalid X-Webhook-Token header or query parameter", http.StatusUnauthorized)
				return
			}
		}

		bodyBytes, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBytes))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				http.Error(w, "Webhook payload too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "Failed to read webhook payload", http.StatusBadRequest)
			return
		}
		payload := string(bodyBytes)

		if err := s.db.UpdateWebhookPayload(ds.ID, payload); err != nil {
			slog.Error("persist webhook payload", "datasource", ds.Name, "err", err)
			http.Error(w, "Failed to persist payload", http.StatusInternalServerError)
			return
		}

		p, err := s.registry.Get(r.Context(), ds.ID, ds.Type, ds.DSN, func() (string, error) {
			return payload, nil
		})
		if err == nil {
			if wp, ok := p.(*provider.WebhookProvider); ok {
				wp.SetPayload(payload)
			}
		}

		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	}
}

// getFuncs returns the helper functions available to our templates.
func (s *Server) getFuncs() template.FuncMap {
	return template.FuncMap{
		"map": func(pairs ...interface{}) (map[string]interface{}, error) {
			if len(pairs)%2 != 0 {
				return nil, fmt.Errorf("invalid map call")
			}
			m := make(map[string]interface{}, len(pairs)/2)
			for i := 0; i < len(pairs); i += 2 {
				key, ok := pairs[i].(string)
				if !ok {
					return nil, fmt.Errorf("map keys must be strings")
				}
				m[key] = pairs[i+1]
			}
			return m, nil
		},
		"add": func(i, j int) int {
			return i + j
		},
		"evaluate": util.Evaluate,
		"mod": func(i, j int) int {
			return i % j
		},
		"shouldHideCol": func(key string, q model.NodeQuery, hideThresholdCols bool) bool {
			if !hideThresholdCols {
				return false
			}
			for _, r := range q.Rules {
				if r.Property == key {
					return true
				}
			}
			return false
		},
		// getWinner runs per cell on every poll; keep it cheap.
		"getWinner": func(val interface{}, key string, rules []model.Rule) string {
			winner := ""
			for _, r := range rules {
				if r.Property != "" && r.Property != key {
					continue
				}

				if util.Evaluate(val, r.Operator, r.Value) {
					if r.State == "danger" {
						return "danger"
					}
					if r.State == "warning" {
						winner = "warning"
					}
					if r.State == "success" && winner == "" {
						winner = "success"
					}
				}
			}
			return winner
		},
	}
}

// --- Helpers for Requests ---

// pathID parses the integer id that follows prefix in the request path.
func pathID(r *http.Request, prefix string) (int, error) {
	return strconv.Atoi(strings.TrimPrefix(r.URL.Path, prefix))
}

// formInt parses an integer form value.
func formInt(r *http.Request, key string) (int, error) {
	return strconv.Atoi(r.FormValue(key))
}

// serverError logs err and replies with a generic 500.
func serverError(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

// lookupError replies 404 with msg for sql.ErrNoRows, otherwise 500.
func lookupError(w http.ResponseWriter, r *http.Request, msg string, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, msg, http.StatusNotFound)
		return
	}
	serverError(w, r, err)
}

// --- Helpers for Rendering ---

// loadTemplates parses all templates once. Pages include the base layout.
func (s *Server) loadTemplates() error {
	funcs := s.getFuncs()
	s.pages = make(map[string]*template.Template)
	s.components = make(map[string]*template.Template)

	pages, err := fs.Glob(web.FS, "templates/*.html")
	if err != nil {
		return err
	}
	for _, p := range pages {
		t, err := template.New("base").Funcs(funcs).ParseFS(web.FS, "templates/layouts/base.html", p)
		if err != nil {
			return fmt.Errorf("parse %s: %w", p, err)
		}
		s.pages[path.Base(p)] = t
	}

	for _, dir := range []string{"templates/components", "templates/modals"} {
		files, err := fs.Glob(web.FS, dir+"/*.html")
		if err != nil {
			return err
		}
		for _, f := range files {
			name := path.Base(f)
			t, err := template.New(name).Funcs(funcs).ParseFS(web.FS, f)
			if err != nil {
				return fmt.Errorf("parse %s: %w", f, err)
			}
			s.components[name] = t
		}
	}
	return nil
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data interface{}) {
	if m, ok := data.(map[string]interface{}); ok {
		m["WriteMode"] = s.isWriteMode(r)
	}

	tmpl, ok := s.pages[name]
	if !ok {
		serverError(w, r, fmt.Errorf("unknown page template %q", name))
		return
	}

	// The same URL serves a full page or a #main-content fragment.
	w.Header().Add("Vary", "HX-Request, HX-Target")
	entry := "base"
	if isMainContentRequest(r) {
		entry = "content"
	}
	if err := tmpl.ExecuteTemplate(w, entry, data); err != nil {
		slog.Error("template execution failed", "template", name, "err", err)
	}
}

// isMainContentRequest reports whether htmx asked to swap only #main-content.
// htmx 4 sends HX-Target as "tag#id", for example "main#main-content".
func isMainContentRequest(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" && strings.HasSuffix(r.Header.Get("HX-Target"), "#main-content")
}

func (s *Server) renderComponent(w http.ResponseWriter, name string, data interface{}) {
	tmpl, ok := s.components[name]
	if !ok {
		slog.Error("unknown component template", "template", name)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	if err := tmpl.Execute(w, data); err != nil {
		slog.Error("template execution failed", "template", name, "err", err)
	}
}

func (s *Server) handleDashboardClone() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid dashboard id", http.StatusBadRequest)
			return
		}
		newName := r.FormValue("name")
		newSlug := util.Slugify(newName)

		if err := s.db.CloneDashboard(id, newName, newSlug); err != nil {
			serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) handleDashboardExport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.URL.Query().Get("id"))
		if err != nil {
			http.Error(w, "Invalid dashboard id", http.StatusBadRequest)
			return
		}
		jsonData, err := s.db.GetDashboardExportData(id)
		if err != nil {
			lookupError(w, r, "Dashboard not found", err)
			return
		}

		s.renderComponent(w, "export_modal.html", map[string]interface{}{
			"JSON": jsonData,
		})
	}
}

func (s *Server) handleDashboardImport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.renderComponent(w, "import_modal.html", nil)
			return
		}

		jsonData := r.FormValue("json_data")
		if err := s.db.ImportDashboardData(jsonData); err != nil {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`<div class="p-3 bg-danger/20 border border-danger/50 text-danger text-xs font-mono rounded">Import failed: ` + html.EscapeString(err.Error()) + `</div>`))
			return
		}

		w.Header().Set("HX-Redirect", "/")
	}
}

func (s *Server) handleDashboardMoveUp() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid dashboard id", http.StatusBadRequest)
			return
		}
		dashes, err := s.db.GetAllDashboards()
		if err != nil {
			serverError(w, r, err)
			return
		}
		var target model.Dashboard
		var prev model.Dashboard
		found := false
		for _, d := range dashes {
			if d.ID == id {
				target = d
				found = true
				break
			}
			prev = d
		}
		if found && prev.ID > 0 && target.GroupID == prev.GroupID {
			if err := s.db.SwapDashboardWeights(target.ID, prev.ID); err != nil {
				serverError(w, r, err)
				return
			}
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

func (s *Server) handleDashboardMoveDown() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid dashboard id", http.StatusBadRequest)
			return
		}
		dashes, err := s.db.GetAllDashboards()
		if err != nil {
			serverError(w, r, err)
			return
		}
		var target model.Dashboard
		var next model.Dashboard
		found := false
		for i, d := range dashes {
			if d.ID == id {
				target = d
				if i+1 < len(dashes) {
					next = dashes[i+1]
				}
				found = true
				break
			}
		}
		if found && next.ID > 0 && target.GroupID == next.GroupID {
			if err := s.db.SwapDashboardWeights(target.ID, next.ID); err != nil {
				serverError(w, r, err)
				return
			}
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

func (s *Server) handleDashboardMoveGroup() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid dashboard id", http.StatusBadRequest)
			return
		}
		grpIDStr := r.FormValue("group_id")

		groupID := 0
		if grpIDStr != "" && grpIDStr != "0" {
			if groupID, err = strconv.Atoi(grpIDStr); err != nil {
				http.Error(w, "Invalid group id", http.StatusBadRequest)
				return
			}
		}

		maxWeight := 0
		dashes, err := s.db.GetAllDashboards()
		if err != nil {
			serverError(w, r, err)
			return
		}
		for _, d := range dashes {
			if d.GroupID == groupID {
				if d.Weight > maxWeight {
					maxWeight = d.Weight
				}
			}
		}

		var groupIDPtr *int = nil
		if groupID > 0 {
			groupIDPtr = &groupID
		}

		if err := s.db.UpdateDashboardGroupAssociation(id, groupIDPtr, maxWeight+1); err != nil {
			serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) handleGroupCreate() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue("name")
		if err := s.db.CreateDashboardGroup(name); err != nil {
			serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) handleGroupDelete() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid group id", http.StatusBadRequest)
			return
		}
		if err := s.db.DeleteDashboardGroup(id); err != nil {
			serverError(w, r, err)
			return
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

func (s *Server) handleGroupRename() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid group id", http.StatusBadRequest)
			return
		}
		name := r.FormValue("name")

		grps, err := s.db.GetAllDashboardGroups()
		if err != nil {
			serverError(w, r, err)
			return
		}
		weight := 0
		for _, g := range grps {
			if g.ID == id {
				weight = g.Weight
				break
			}
		}

		if err := s.db.UpdateDashboardGroup(id, name, weight); err != nil {
			serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) handleGroupMoveUp() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid group id", http.StatusBadRequest)
			return
		}
		grps, err := s.db.GetAllDashboardGroups()
		if err != nil {
			serverError(w, r, err)
			return
		}
		var target model.DashboardGroup
		var prev model.DashboardGroup
		found := false
		for _, g := range grps {
			if g.ID == id {
				target = g
				found = true
				break
			}
			prev = g
		}
		if found && prev.ID > 0 {
			if err := s.db.SwapDashboardGroupWeights(target.ID, prev.ID); err != nil {
				serverError(w, r, err)
				return
			}
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

func (s *Server) handleGroupMoveDown() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := formInt(r, "id")
		if err != nil {
			http.Error(w, "Invalid group id", http.StatusBadRequest)
			return
		}
		grps, err := s.db.GetAllDashboardGroups()
		if err != nil {
			serverError(w, r, err)
			return
		}
		var target model.DashboardGroup
		var next model.DashboardGroup
		found := false
		for i, g := range grps {
			if g.ID == id {
				target = g
				if i+1 < len(grps) {
					next = grps[i+1]
				}
				found = true
				break
			}
		}
		if found && next.ID > 0 {
			if err := s.db.SwapDashboardGroupWeights(target.ID, next.ID); err != nil {
				serverError(w, r, err)
				return
			}
		}
		w.Header().Set("HX-Refresh", "true")
	}
}
