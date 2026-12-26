package httpsrv

func init() {
	registerAdminModule("users", "用户与权益", map[string]adminRoute{
		"users":                  {h: (*Server).adminUsers, ro: true},
		"user_create":            {h: (*Server).adminUsers},
		"user_set_level":         {h: (*Server).adminUsers},
		"user_set_relay_enabled": {h: (*Server).adminUsers},
		"user_toggle":            {h: (*Server).adminUsers},
		"user_set_rpm_unlimited": {h: (*Server).adminUsers},
		"user_reset_pass":        {h: (*Server).adminUsers},
		"user_sources":           {h: (*Server).adminUsers, ro: true},
		"user_batch":             {h: (*Server).adminUsers},
		"user_grant_get":         {h: (*Server).adminUserGrant},
		"user_grant_add":         {h: (*Server).adminUserGrant},
		"user_grant_save":        {h: (*Server).adminUserGrant},
		"user_grant_reset":       {h: (*Server).adminUserGrant},
		"user_grant_del":         {h: (*Server).adminUserGrant},
		"user_grant_usage":       {h: (*Server).adminUserGrant},
		"user_grant_resume":      {h: (*Server).adminUserGrant},
		"user_plan_get":          {h: (*Server).adminUserPlan},
		"user_plan_add":          {h: (*Server).adminUserPlan},
		"user_plan_del":          {h: (*Server).adminUserPlan},
		"user_source_settings":   {h: (*Server).adminSettingsExt, ro: true},
		"user_source_set":        {h: (*Server).adminSettingsExt},
		"user_bindings":          {h: adminUserBindingHandler, ro: true},
		"user_binding_del":       {h: adminUserBindingHandler},
		"user_binding_add":       {h: adminUserBindingHandler},
	})
}
