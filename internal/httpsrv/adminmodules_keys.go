package httpsrv

func init() {
	registerAdminModule("keys", "密钥", map[string]adminRoute{
		"keys":              {h: (*Server).adminKeys, ro: true},
		"key_create":        {h: (*Server).adminKeys},
		"key_toggle":        {h: (*Server).adminKeys},
		"key_delete":        {h: (*Server).adminKeys},
		"key_type_update":   {h: (*Server).adminKeys},
		"key_ds_toggle":     {h: (*Server).adminKeys},
		"key_rep_toggle":    {h: (*Server).adminKeys},
		"key_prefer_toggle": {h: (*Server).adminKeys},
		"key_batch":         {h: (*Server).adminKeys},
		"key_limit_update":  {h: (*Server).adminKeys},
		"key_access_get":    {h: (*Server).adminKeys, ro: true},
		"key_access_update": {h: (*Server).adminKeys},
		"key_compat_set":    {h: adminKeyCompatSetHandler},
	})
}
