package httpsrv

func init() {
	registerAdminModule("dispatch", "调度与会话", map[string]adminRoute{
		"session_settings":          {h: (*Server).adminSettings, ro: true},
		"session_set":               {h: (*Server).adminSettings},
		"dispatch_settings":         {h: (*Server).adminDispatch, ro: true},
		"dispatch_set":              {h: (*Server).adminDispatch},
		"dispatch_circuit_status":   {h: (*Server).adminDispatch, ro: true},
		"dispatch_circuit_reset":    {h: (*Server).adminDispatch},
		"dispatch_health_status":    {h: (*Server).adminDispatch, ro: true},
		"dispatch_audit_list":       {h: (*Server).adminDispatch, ro: true},
		"dispatch_session_bindings": {h: (*Server).adminDispatch, ro: true},
		"dispatch_logs":             {h: (*Server).adminDispatch, ro: true},
		"context_diag_detail":       {h: (*Server).adminContext, ro: true},
		"context_diag_stats":        {h: (*Server).adminContext, ro: true},
	})
}
