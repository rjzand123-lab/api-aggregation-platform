package httpsrv

func init() {
	registerAdminModule("security", "权限与风控", map[string]adminRoute{
		"csrf":                 {h: adminCSRFHandler, ro: true, pub: true},
		"version":              {h: (*Server).adminVersion, ro: true, pub: true},
		"login":                {h: adminLoginHandler, pub: true},
		"logout":               {h: adminLogoutHandler, perm: "admin:read"},
		"me":                   {h: adminMeHandler, ro: true, perm: "admin:read"},
		"admin_pass_change":    {h: (*Server).adminPassChange, perm: "admin:read"},
		"user_auth_settings":   {h: (*Server).adminSettingsUserAuth, ro: true},
		"user_auth_set":        {h: (*Server).adminSettingsUserAuth},
		"user_auth_keys":       {h: (*Server).adminSettingsUserAuth, ro: true},
		"user_auth_key_create": {h: (*Server).adminSettingsUserAuth},
		"user_auth_key_rotate": {h: (*Server).adminSettingsUserAuth},
		"user_auth_key_revoke": {h: (*Server).adminSettingsUserAuth},
		"admin_role_list":      {h: adminRBACHandler, ro: true, perm: "admin:manage"},
		"admin_perm_list":      {h: adminRBACHandler, ro: true, perm: "admin:manage"},
		"admin_admin_list":     {h: adminRBACHandler, ro: true, perm: "admin:manage"},
		"admin_role_create":    {h: adminRBACHandler, perm: "admin:manage"},
		"admin_role_update":    {h: adminRBACHandler, perm: "admin:manage"},
		"admin_role_delete":    {h: adminRBACHandler, perm: "admin:manage"},
		"admin_role_assign":    {h: adminRBACHandler, perm: "admin:manage"},
		"risk_events":          {h: adminRiskEventsHandler, ro: true, perm: "risk:read"},
		"risk_event_detail":    {h: adminRiskEventsHandler, ro: true, perm: "risk:read"},
	})
}
