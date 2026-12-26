package httpsrv

func init() {
	registerAdminModule("sources", "渠道与供应商", map[string]adminRoute{
		"sources":                   {h: (*Server).adminSources, ro: true},
		"source_save":               {h: (*Server).adminSources},
		"source_delete":             {h: (*Server).adminSources},
		"source_toggle":             {h: (*Server).adminSources},
		"source_clone":              {h: (*Server).adminSources},
		"source_fetch_models":       {h: (*Server).adminSourceTest},
		"alipay_catalog":            {h: (*Server).alipayCatalog},
		"source_test":               {h: (*Server).adminSourceTest},
		"source_health":             {h: (*Server).adminSourceHealth, ro: true},
		"import_measured_budget":    {h: (*Server).adminImportMeasuredBudget},
		"source_key_test":           {h: (*Server).adminSourceTest},
		"source_speed_test":         {h: (*Server).adminSourceTest},
		"source_probe_thinking":     {h: (*Server).adminSourceTest},
		"source_probe_input_budget": {h: (*Server).adminSourceTest},
		"source_key_list":           {h: adminSourceKeyManageHandler, ro: true},
		"source_key_toggle":         {h: adminSourceKeyManageHandler},
		"source_keys_toggle_all":    {h: adminSourceKeyManageHandler},
		"source_keys_reveal":        {h: adminSourceKeyManageHandler},
		"source_rating_list":        {h: (*Server).adminContrib, ro: true},
		"source_rating_set":         {h: (*Server).adminContrib},
		"source_rating_set_bulk":    {h: adminSourceRatingSetBulkHandler},
		"providers_list":            {h: (*Server).adminProviders, ro: true},
		"provider_save":             {h: (*Server).adminProviders},
		"provider_delete":           {h: (*Server).adminProviders},
		"accounts_bindings_list":    {h: (*Server).adminModelBindings, ro: true},
	})
}
