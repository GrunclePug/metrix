package http

import (
	"encoding/json"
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
		groups, err := s.db.GetAllDashboardGroups()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		dashboards, err := s.db.GetAllDashboards()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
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

		var activeGroups []model.DashboardGroup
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

		var node model.Node
		if err := json.NewDecoder(r.Body).Decode(&node); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		node.W = 48
		node.H = 24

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

		var node model.Node
		if err := json.NewDecoder(r.Body).Decode(&node); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		node.ID = id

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

		type QueryResultGroup struct {
			Query   model.NodeQuery
			Results []provider.Result
		}

		var queryGroups []QueryResultGroup

		for _, q := range node.Queries {
			res, err := p.Fetch(q.Query)
			if err != nil {
				s.renderComponent(w, "node_error.html", fmt.Sprintf("Query failed: %v", err))
				return
			}
			queryGroups = append(queryGroups, QueryResultGroup{q, res})
		}

		payload := struct {
			Node        model.Node
			Dashboard   model.Dashboard
			QueryGroups []QueryResultGroup
			Util        interface{}
		}{node, dash, queryGroups, nil}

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
		"map": func(pairs ...interface{}) (map[string]interface{}, error) {
			if len(pairs)%2 != 0 {
				return nil, fmt.Errorf("invalid map call")
			}
			m := make(map[string]interface{})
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
		if ops[i] != "" {
			// Skip completely untouched default blank rule rows to avoid cluttering configuration.
			if props[i] == "" && vals[i] == "" && ops[i] == "==" && states[i] == "success" {
				continue
			}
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
	if m, ok := data.(map[string]interface{}); ok {
		m["WriteMode"] = s.isWriteMode(r)
	}

	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "main-content" {
		tmpl := template.New(name).Funcs(s.getFuncs())
		tmpl, err := tmpl.ParseFS(web.FS, "templates/"+name)
		if err != nil {
			log.Printf("Template Parse Error: %v", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		err = tmpl.ExecuteTemplate(w, "content", data)
		if err != nil {
			log.Printf("Template Execution Error: %v", err)
		}
		return
	}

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

	err = tmpl.ExecuteTemplate(w, "base", data)
	if err != nil {
		log.Printf("Template Execution Error: %v", err)
	}
}

func (s *Server) renderComponent(w http.ResponseWriter, name string, data interface{}) {
	tmpl := template.New(name).Funcs(s.getFuncs())
	var path string
	if strings.HasSuffix(name, "_form.html") || strings.HasSuffix(name, "_modal.html") {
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

func (s *Server) handleDashboardClone() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		newName := r.FormValue("name")
		newSlug := slugify(newName)

		if err := s.db.CloneDashboard(id, newName, newSlug); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) handleDashboardExport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.URL.Query().Get("id"))
		jsonData, err := s.db.GetDashboardExportData(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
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
			w.Write([]byte(fmt.Sprintf(`<div class="p-3 bg-danger/20 border border-danger/50 text-danger text-xs font-mono rounded">Import failed: %s</div>`, err.Error())))
			return
		}

		w.Header().Set("HX-Redirect", "/")
	}
}

func (s *Server) handleDashboardMoveUp() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		dashes, _ := s.db.GetAllDashboards()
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
			tw := target.Weight
			target.Weight = prev.Weight
			prev.Weight = tw
			_ = s.db.UpdateDashboard(target)
			_ = s.db.UpdateDashboard(prev)
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

func (s *Server) handleDashboardMoveDown() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		dashes, _ := s.db.GetAllDashboards()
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
			tw := target.Weight
			target.Weight = next.Weight
			next.Weight = tw
			_ = s.db.UpdateDashboard(target)
			_ = s.db.UpdateDashboard(next)
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

func (s *Server) handleDashboardMoveGroup() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		grpIDStr := r.FormValue("group_id")
		
		groupID := 0
		if grpIDStr != "" && grpIDStr != "0" {
			groupID, _ = strconv.Atoi(grpIDStr)
		}

		maxWeight := 0
		dashes, _ := s.db.GetAllDashboards()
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
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) handleGroupCreate() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue("name")
		if err := s.db.CreateDashboardGroup(name); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) handleGroupDelete() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		if err := s.db.DeleteDashboardGroup(id); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

func (s *Server) handleGroupRename() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		name := r.FormValue("name")

		grps, _ := s.db.GetAllDashboardGroups()
		weight := 0
		for _, g := range grps {
			if g.ID == id {
				weight = g.Weight
				break
			}
		}

		if err := s.db.UpdateDashboardGroup(id, name, weight); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) handleGroupMoveUp() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		grps, _ := s.db.GetAllDashboardGroups()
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
			tw := target.Weight
			target.Weight = prev.Weight
			prev.Weight = tw
			_ = s.db.UpdateDashboardGroup(target.ID, target.Name, target.Weight)
			_ = s.db.UpdateDashboardGroup(prev.ID, prev.Name, prev.Weight)
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

func (s *Server) handleGroupMoveDown() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.FormValue("id"))
		grps, _ := s.db.GetAllDashboardGroups()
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
			tw := target.Weight
			target.Weight = next.Weight
			next.Weight = tw
			_ = s.db.UpdateDashboardGroup(target.ID, target.Name, target.Weight)
			_ = s.db.UpdateDashboardGroup(next.ID, next.Name, next.Weight)
		}
		w.Header().Set("HX-Refresh", "true")
	}
}

func slugify(s string) string {
	s = strings.ToLower(s)
	var res []rune
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			res = append(res, r)
		} else if r == ' ' || r == '-' || r == '_' {
			res = append(res, '-')
		}
	}
	return strings.Trim(string(res), "-")
}
