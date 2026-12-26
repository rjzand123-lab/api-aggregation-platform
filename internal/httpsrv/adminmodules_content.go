package httpsrv

func init() {
	registerAdminModule("content", "内容与工单", map[string]adminRoute{
		"announcement_list":        {h: adminAnnouncementHandler, ro: true},
		"announcement_save":        {h: adminAnnouncementHandler},
		"announcement_delete":      {h: adminAnnouncementHandler},
		"content_list":             {h: adminContentHandler, ro: true},
		"content_get":              {h: adminContentHandler, ro: true},
		"content_save":             {h: adminContentHandler},
		"content_toggle":           {h: adminContentHandler},
		"moderation_settings":      {h: adminModerationHandler, ro: true},
		"moderation_set":           {h: adminModerationHandler},
		"moderation_records":       {h: adminModerationHandler, ro: true},
		"moderation_record":        {h: adminModerationHandler, ro: true},
		"moderation_rules":         {h: adminModerationHandler, ro: true},
		"moderation_selftest":      {h: adminModerationHandler, ro: true},
		"moderation_retention_set": {h: adminModerationHandler},
		"moderation_purge":         {h: adminModerationHandler},
		"tickets":                  {h: adminTicketsHandler, ro: true},
		"ticket_get":               {h: adminTicketsHandler, ro: true},
		"ticket_reply":             {h: adminTicketsHandler},
		"ticket_close":             {h: adminTicketsHandler},
		"ticket_unban":             {h: adminTicketsHandler},
		"ticket_complete":          {h: adminTicketsHandler},
		"checkin_penalties":        {h: adminCheckinPenaltyHandler, ro: true},
		"checkin_penalty_lift":     {h: adminCheckinPenaltyHandler},
		"contrib_list":             {h: (*Server).adminContrib, ro: true},
		"contrib_approve":          {h: (*Server).adminContrib},
		"contrib_reject":           {h: (*Server).adminContrib},
	})
}
