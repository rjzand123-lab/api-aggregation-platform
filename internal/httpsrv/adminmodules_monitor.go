package httpsrv

func init() {
	registerAdminModule("monitor", "日志与监控", map[string]adminRoute{
		"dashboard":         {h: adminDashboardHandler, ro: true},
		"cross":             {h: (*Server).adminCross, ro: true},
		"cross_key":         {h: (*Server).adminCross, ro: true},
		"logs":              {h: (*Server).adminLogs, ro: true},
		"logs_session":      {h: (*Server).adminLogs, ro: true},
		"table_stats":       {h: (*Server).adminTableStats, ro: true},
		"logs_purge":        {h: (*Server).adminLogs, perm: "audit:write"},
		"log_payload":       {h: (*Server).adminLogs, ro: true},
		"audit_logs":        {h: adminAuditLogsHandler, ro: true},
		"probe_logs":        {h: (*Server).adminSettingsExt, ro: true},
		"debug_logic":       {h: adminDebugLogicHandler},
		"debug_log":         {h: (*Server).adminSettingsExt, ro: true},
		"audit_ops":         {h: adminAuditOpsHandler, ro: true, perm: "audit:read"},
		"audit_ops_detail":  {h: adminAuditOpsHandler, ro: true, perm: "audit:read"},
		"alerts_list":       {h: adminAlertsHandler, ro: true, perm: "risk:read"},
		"alert_ack":         {h: adminAlertsHandler, perm: "risk:write"},
		"alert_rules_get":   {h: adminAlertsHandler, ro: true, perm: "risk:read"},
		"alert_rules_set":   {h: adminAlertsHandler, perm: "risk:write"},
		"diagnose_errors":   {h: adminMetricsHandler, ro: true, perm: "audit:read"},
		"token_diff":        {h: adminMetricsHandler, ro: true, perm: "audit:read"},
		"provider_stats":    {h: adminMetricsHandler, ro: true, perm: "audit:read"},
		"usage_stats":       {h: adminMetricsHandler, ro: true, perm: "audit:read"},
		"dashboard_metrics": {h: adminMetricsHandler, ro: true, perm: "audit:read"},
	})
}
