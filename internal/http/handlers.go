package http

import (
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/grunclepug/metrix/internal/model"
	"github.com/grunclepug/metrix/internal/provider"
	"github.com/grunclepug/metrix/internal/util"
	"github.com/grunclepug/metrix/internal/web"
)

// handleIndex renders the list of all available dashboards.
func (s *Server) handleIndex() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dashboards, err := s.db.GetAllDashboards()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.render(w, r, "index.html", map[string]interface{}{
			"Dashboards": dashboards,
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
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		// HTMX redirect to the new dashboard
		w.Header().Set("HX-Redirect", "/d/view/"+dash.Slug)
	}
}

// handleDashboardEdit manages updating dashboard settings.
func (s *Server) handleDashboardEdit() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/d/edit/"))

		if r.Method == http.MethodGet {
			dash, _ := s.db.GetDashboardByID(id)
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
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("HX-Redirect", "/d/view/"+dash.Slug)
	}
}

func (s *Server) handleDashboardDelete() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		if err := s.db.DeleteDashboard(id); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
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
			http.Error(w, err.Error(), http.StatusInternalServerError)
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
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("HX-Redirect", "/datasources")
	}
}

// handleDatasourceEdit manages updating datasource settings.
func (s *Server) handleDatasourceEdit() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/datasources/edit/"))

		if r.Method == http.MethodGet {
			ds, _ := s.db.GetDatasourceByID(id)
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
			http.Error(w, err.Error(), http.StatusInternalServerError)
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
		id, _ := strconv.Atoi(r.FormValue("id"))
		if err := s.db.DeleteDatasource(id); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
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
			dashID, _ := strconv.Atoi(r.URL.Query().Get("dashboard_id"))
			datasources, _ := s.db.GetAllDatasources()
			s.renderComponent(w, "node_form.html", map[string]interface{}{
				"DashboardID": dashID,
				"Datasources": datasources,
			})
			return
		}

		dashID, _ := strconv.Atoi(r.FormValue("dashboard_id"))
		refreshInt, _ := strconv.Atoi(r.FormValue("refresh_interval"))
		dsID, _ := strconv.Atoi(r.FormValue("datasource_id"))

		node := model.Node{
			DashboardID:        dashID,
			DatasourceID:       dsID,
			Slug:               r.FormValue("slug"),
			Type:               r.FormValue("type"),
			Title:              r.FormValue("title"),
			Query:              r.FormValue("query"),
			Unit:               r.FormValue("unit"),
			LabelKey:           r.FormValue("label_key"),
			ValueKey:           r.FormValue("value_key"),
			ColorMode:          r.FormValue("color_mode"),
			ScaleContent:       r.FormValue("scale_content") == "on",
			HideValue:          r.FormValue("hide_value") == "on",
			HideThresholdCols:  r.FormValue("hide_threshold_cols") == "on",
			RefreshInterval:    refreshInt,
			W:                  8,
			H:                  4,
			Rules:              s.parseRulesFromForm(r),
		}

		if err := s.db.CreateNode(node); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

// handleNodeEdit updates existing node configuration and rules.
func (s *Server) handleNodeEdit() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/n/edit/"))

		if r.Method == http.MethodGet {
			node, _ := s.db.GetNodeByID(id)
			datasources, _ := s.db.GetAllDatasources()
			s.renderComponent(w, "node_form.html", map[string]interface{}{
				"Node":        node,
				"Datasources": datasources,
			})
			return
		}

		node, _ := s.db.GetNodeByID(id)
		dsID, _ := strconv.Atoi(r.FormValue("datasource_id"))

		node.Title = r.FormValue("title")
		node.Slug = r.FormValue("slug")
		node.Type = r.FormValue("type")
		node.DatasourceID = dsID
		node.Query = r.FormValue("query")
		node.Unit = r.FormValue("unit")
		node.LabelKey = r.FormValue("label_key")
		node.ValueKey = r.FormValue("value_key")
		node.ColorMode = r.FormValue("color_mode")
		node.ScaleContent = r.FormValue("scale_content") == "on"
		node.HideValue = r.FormValue("hide_value") == "on"
		node.HideThresholdCols = r.FormValue("hide_threshold_cols") == "on"
		node.RefreshInterval, _ = strconv.Atoi(r.FormValue("refresh_interval"))
		node.Rules = s.parseRulesFromForm(r)

		if err := s.db.UpdateNode(node); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

// handleNodeDelete removes a single tile.
func (s *Server) handleNodeDelete() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		if err := s.db.DeleteNode(id); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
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
			http.Error(w, "Dashboard not found", http.StatusNotFound)
			return
		}

		nodes, err := s.db.GetNodesByDashboard(dash.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		data := map[string]interface{}{
			"Dashboard": dash,
			"Nodes":     nodes,
		}
		s.render(w, r, "dashboard.html", data)
	}
}

// handleNodeData is the heart of the HTMX telemetry loop.
// It fetches live data, evaluates rules, and returns a single component.
func (s *Server) handleNodeData() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nodeID, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/node/data/"))

		node, err := s.db.GetNodeByID(nodeID)
		if err != nil {
			s.renderComponent(w, "node_error.html", "Node not found")
			return
		}

		dash, _ := s.db.GetDashboardByID(node.DashboardID)

		if node.DatasourceID <= 0 {
			s.renderComponent(w, "node_error.html", "No datasource assigned to this node. Edit settings to select one.")
			return
		}

		ds, err := s.db.GetDatasourceByID(node.DatasourceID)
		if err != nil {
			s.renderComponent(w, "node_error.html", fmt.Sprintf("Datasource not found: %v", err))
			return
		}

		p, err := s.registry.Get(ds.ID, ds.Type, ds.DSN, ds.LastPayload)
		if err != nil {
			s.renderComponent(w, "node_error.html", fmt.Sprintf("Failed to initialize provider: %v", err))
			return
		}

		results, err := p.Fetch(node.Query)
		if err != nil {
			s.renderComponent(w, "node_error.html", fmt.Sprintf("Query failed: %v", err))
			return
		}

		payload := struct {
			Node      model.Node
			Dashboard model.Dashboard
			Results   []provider.Result
			Util      interface{}
		}{node, dash, results, nil}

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

		id, _ := strconv.Atoi(r.FormValue("id"))
		x, _ := strconv.Atoi(r.FormValue("x"))
		y, _ := strconv.Atoi(r.FormValue("y"))
		w_val, _ := strconv.Atoi(r.FormValue("w"))
		h_val, _ := strconv.Atoi(r.FormValue("h"))
		weight, _ := strconv.Atoi(r.FormValue("weight"))

		if x < 1 {
			x = 1
		}
		if y < 1 {
			y = 1
		}

		err := s.db.UpdateNodePosition(id, x, y, w_val, h_val, weight)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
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

		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "Failed to read webhook payload", http.StatusBadRequest)
			return
		}
		payload := string(bodyBytes)

		// Optional secret token check
		if ds.DSN != "" {
			token := r.Header.Get("X-Webhook-Token")
			if token == "" {
				token = r.URL.Query().Get("token")
			}
			if token != ds.DSN {
				http.Error(w, "Unauthorized: Invalid X-Webhook-Token header or query parameter", http.StatusUnauthorized)
				return
			}
		}

		if err := s.db.UpdateWebhookPayload(ds.ID, payload); err != nil {
			http.Error(w, "Failed to persist payload", http.StatusInternalServerError)
			return
		}

		p, err := s.registry.Get(ds.ID, ds.Type, ds.DSN, payload)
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
		"evaluate": util.Evaluate,
		"mod": func(i, j int) int {
			return i % j
		},
		"shouldHideCol": func(key string, node model.Node) bool {
			if !node.HideThresholdCols {
				return false
			}
			for _, r := range node.Rules {
				if r.Property == key {
					return true
				}
			}
			return false
		},
		"getWinner": func(val interface{}, key string, rules []model.Rule) string {
			winner := ""
			log.Printf("Evaluating Key: %s, Value: %v, Rules Count: %d", key, val, len(rules))
			for _, r := range rules {
				log.Printf("Checking Rule: Property=%s, Operator=%s, Value=%s", r.Property, r.Operator, r.Value)
				if r.Property != "" && r.Property != key {
					continue
				}

				if util.Evaluate(val, r.Operator, r.Value) {
					log.Printf("Rule Matched! State: %s", r.State)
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

// parseRulesFromForm zips the parallel arrays from the form into a slice of model.Rule.
func (s *Server) parseRulesFromForm(r *http.Request) []model.Rule {
	r.ParseForm()
	props := r.Form["rule_property[]"]
	ops := r.Form["rule_operator[]"]
	vals := r.Form["rule_value[]"]
	states := r.Form["rule_state[]"]

	rules := make([]model.Rule, 0)
	for i := 0; i < len(ops); i++ {
		if ops[i] != "" && vals[i] != "" {
			rules = append(rules, model.Rule{
				Property: props[i],
				Operator: ops[i],
				Value:    vals[i],
				State:    states[i],
			})
		}
	}
	return rules
}

// --- Helpers for Rendering ---
func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data interface{}) {
	tmpl := template.New("base").Funcs(s.getFuncs())
	tmpl, err := tmpl.ParseFS(
		web.FS,
		"templates/layouts/base.html",
		"templates/"+name,
	)
	if err != nil {
		log.Printf("Template Parse Error: %v", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if m, ok := data.(map[string]interface{}); ok {
		m["WriteMode"] = s.isWriteMode(r)
	}

	err = tmpl.ExecuteTemplate(w, "base", data)
	if err != nil {
		log.Printf("Template Execution Error: %v", err)
	}
}

func (s *Server) renderComponent(w http.ResponseWriter, name string, data interface{}) {
	tmpl := template.New(name).Funcs(s.getFuncs())
	var path string
	if strings.HasSuffix(name, "_form.html") {
		path = "templates/modals/" + name
	} else {
		path = "templates/components/" + name
	}
	tmpl, err := tmpl.ParseFS(web.FS, path)
	if err != nil {
		log.Printf("Template Parse Error: %v", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	err = tmpl.Execute(w, data)
	if err != nil {
		log.Printf("Template Execution Error: %v", err)
	}
}
