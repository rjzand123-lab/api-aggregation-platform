package httpsrv

func init() {
	registerAdminModule("models", "模型", map[string]adminRoute{
		"models":                          {h: (*Server).adminModels, ro: true},
		"model_save":                      {h: (*Server).adminModels},
		"model_toggle":                    {h: (*Server).adminModels},
		"model_definitions_list":          {h: (*Server).adminModelCenter, ro: true},
		"model_definitions_save":          {h: (*Server).adminModelCenter},
		"model_versions_list":             {h: (*Server).adminModelCenter, ro: true},
		"model_versions_save":             {h: (*Server).adminModelCenter},
		"upstream_models_list":            {h: (*Server).adminModelCenter, ro: true},
		"upstream_models_save":            {h: (*Server).adminModelCenter},
		"model_capability_snapshots_list": {h: (*Server).adminModelCenter, ro: true},
		"model_price_versions_list":       {h: (*Server).adminModelCenter, ro: true},
		"model_price_versions_save":       {h: (*Server).adminModelCenter},
		"model_bindings_list":             {h: (*Server).adminModelBindings, ro: true},
		"model_bindings_save":             {h: (*Server).adminModelBindings},
		"model_bindings_delete":           {h: (*Server).adminModelBindings},
		"abilities_rebuild":               {h: (*Server).adminModelBindings},
	})
}
