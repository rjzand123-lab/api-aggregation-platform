package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"sort"
	"strings"
)

var adminHandlers = map[string]adminRoute{}
var adminTitles = map[string]string{}

func registerAdminModule(module, title string, routes map[string]adminRoute) {
	if module == "" || title == "" || adminTitles[module] != "" {
		panic("invalid admin module: " + module)
	}
	adminTitles[module] = title
	for route, e := range routes {
		if _, exists := adminHandlers[route]; exists || route == "" || e.h == nil {
			panic("invalid admin route: " + route)
		}
		e.module = module
		e.sensitive = strings.Contains(route, "reveal") || strings.Contains(route, "export") || route == "log_payload" || route == "debug_log"
		if !e.ro || e.sensitive {
			e.audit = module + "." + route
			perm := e.permCode(route)
			e.critical = !e.pub && (module == "finance" || module == "orders" || module == "settings" ||
				module == "plugins" || module == "worker" || module == "config" || perm == "admin:manage" || perm == "settings:write" ||
				strings.Contains(route, "_grant_") || strings.HasSuffix(route, "_settings") || route == "dispatch_set" || e.sensitive)
		}
		adminHandlers[route] = e
	}
}

func assertAdminRoutes() {
	for name, e := range adminHandlers {
		if e.h == nil || e.module == "" || (!e.ro && e.audit == "") {
			panic("admin route missing metadata: " + name)
		}
	}
	for _, name := range []string{"login", "csrf", "me", "menu_layout", "worker_jobs", "config_schema"} {
		if _, ok := adminHandlers[name]; !ok {
			panic("missing admin route: " + name)
		}
	}
}

type adminModuleMenu struct {
	Code   string   `json:"code"`
	Title  string   `json:"title"`
	Routes []string `json:"routes"`
}

func (s *Server) adminModulesFor(sess *session, r *http.Request) []adminModuleMenu {
	modules := []adminModuleMenu{}
	if sess == nil {
		return modules
	}
	rows, err := s.App.DB.Query(`SELECT a.role_id,p.perm FROM admins a LEFT JOIN admin_role_permissions p
 ON a.role_id=p.role_id WHERE a.id=? AND a.enabled=1`, sess.UID)
	if err != nil || len(rows) == 0 {
		return modules
	}
	perms := map[string]bool{}
	for _, row := range rows {
		if row["role_id"] == nil || appInt(row, "role_id") <= 0 {
			perms["*"] = true
		}
		perms[strOf(row, "perm")] = true
	}
	self := s.selfUseShrink(r)
	visible := map[string][]string{}
	for name, e := range adminHandlers {
		if e.pub || self && app.SelfUseHidesAdminRoute(name) {
			continue
		}
		if perms["*"] || perms[e.permCode(name)] || adminSelfServedRoute(name) {
			visible[e.module] = append(visible[e.module], name)
		}
	}
	for code, names := range visible {
		sort.Strings(names)
		modules = append(modules, adminModuleMenu{code, adminTitles[code], names})
	}
	sort.Slice(modules, func(i, j int) bool { return modules[i].Code < modules[j].Code })
	return modules
}
