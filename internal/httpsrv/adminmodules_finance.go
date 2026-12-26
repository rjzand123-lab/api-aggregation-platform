package httpsrv

func init() {
	registerAdminModule("finance", "计费与定价", map[string]adminRoute{
		"balance_adjust":       {h: (*Server).adminBilling},
		"balance_logs":         {h: (*Server).adminBilling, ro: true},
		"key_quotas":           {h: (*Server).adminBilling, ro: true},
		"key_quota_set":        {h: (*Server).adminBilling},
		"balance_convert":      {h: (*Server).adminBilling},
		"reconcile_run":        {h: (*Server).adminReconcile},
		"reconcile_runs":       {h: (*Server).adminReconcile, ro: true},
		"finance_anomalies":    {h: (*Server).adminReconcile, ro: true},
		"finance_anomaly_fix":  {h: (*Server).adminReconcile},
		"price_list":           {h: (*Server).adminPrices, ro: true},
		"plan_pricing":         {h: (*Server).adminPlanPricing, ro: true},
		"price_save":           {h: (*Server).adminPrices},
		"price_delete":         {h: (*Server).adminPrices},
		"billing_switch":       {h: (*Server).adminPrices},
		"price_group_save":     {h: (*Server).adminPrices},
		"price_group_assign":   {h: (*Server).adminPrices},
		"price_models":         {h: (*Server).adminPrices, ro: true},
		"balance":              {h: (*Server).adminSourceTest, ro: true},
		"plan_params_settings": {h: (*Server).adminSettingsExt, ro: true},
		"plan_params_set":      {h: (*Server).adminSettingsExt},
		"plan_recalc":          {h: (*Server).adminSettingsExt},
	})
}
