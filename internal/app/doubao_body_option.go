// 豆包：请求体的 option / client_meta / ext 三块组装（从 doubao_body.go 拆出）。
//
// 关键约束：模型与档位**三写**（conversation_init_ext / model_config /
// aggregate_params）。只写一处时上游照样回 200 与完整流，但用的是上一次的
// 模型，没有任何错误帧提示写漏了（实测 2026-10-22）。
package app

// doubaoBuildBody 组装完整请求体
func doubaoBuildBody(model, prompt string, body map[string]any) map[string]any {
	task := doubaoIsTaskModel(model)
	// 未显式指定档位时用该模型的默认档，不是无脑 5
	effort := doubaoReasoningWire(body["reasoning_effort"], DoubaoDefaultEffort(model))
	// 关闭思考：上游用 need_deep_think=0 表达（实测 2026-12-13：0/2 都不产生思考块）
	off := doubaoThinkOff(body["reasoning_effort"])

	agentMode := DoubaoAgentModeChat
	modeID := DoubaoModeIDChat
	deepThink := DoubaoDeepThinkOn
	if task {
		agentMode = DoubaoAgentModeTask
		modeID = DoubaoModeIDTask
		// 任务模型沿用抓包到的真实形态 10001，不是 3
		deepThink = DoubaoDeepThinkTask
	}
	if off {
		deepThink = DoubaoDeepThinkOff
	}

	now := nowMs()
	return map[string]any{
		"messages":     []any{doubaoUserMessage(prompt)},
		"option":       doubaoOption(model, effort, agentMode, modeID, deepThink, now),
		"client_meta":  doubaoClientMeta(),
		"user_context": []any{},
		"ext":          doubaoExt(agentMode, deepThink),
	}
}

// doubaoOption 构造 option 块
func doubaoOption(model string, effort, agentMode int, modeID string, deepThink int, now int64) map[string]any {
	// general_task_param：option 里是对象，ext 里是字符串化 JSON（双层编码，
	// 那份字面量在 doubaoExt 里）。这里只放对象形态。
	return map[string]any{
		"send_message_scene":     "",
		"create_time_ms":         now,
		"collect_id":             "",
		"is_audio":               false,
		"answer_with_suggest":    false,
		"agent_mode":             agentMode, // 数字
		"conversation_mode":      doubaoConvMode(doubaoIsTaskModel(model), deepThink),
		"tts_switch":             false,
		"need_deep_think":        deepThink, // 数字：0 / 3 / 10001
		"click_clear_context":    false,
		"from_suggest":           false,
		"is_regen":               false,
		"is_replace":             false,
		"is_from_click_option":   false,
		"is_from_click_softlink": false,
		"disable_sse_cache":      false,
		"select_text_action":     "",
		"is_select_text":         false,
		"resend_for_regen":       false,
		"scene_type":             0,
		"unique_key":             doubaoUUID(),
		"start_seq":              0,
		// 首轮恒为 true：本协议不复用会话，见 doubao_body_prompt.go
		"need_create_conversation": true,
		"conversation_init_option": map[string]any{"need_ack_conversation": true},
		"conversation_init_ext":    doubaoConvInitExt(model, effort, modeID),
		"regen_query_id":           []any{},
		"edit_query_id":            []any{},
		"regen_instruction":        "",
		"no_replace_for_regen":     false,
		"message_from":             0,
		"shared_app_name":          "",
		"shared_app_id":            "",
		// 必须为 true，否则上游不下发增量帧（只给整段一次性块）
		"sse_recv_event_options":    map[string]any{"support_chunk_delta": true},
		"support_lazy_fetch_stream": true,
		"is_ai_playground":          false,
		"is_old_user":               true,
		"general_task_param":        map[string]any{"server_do_compare": true},
		"recovery_option": map[string]any{
			"is_recovery":            false,
			"req_create_time_sec":    now / 1000,
			"append_sse_event_scene": 0,
		},
		"message_storage_type":        0,
		"related_deleted_message_ids": map[string]any{},
		"connector_info_list":         []any{},
		"model_config":                doubaoModelConfig(model, effort),
		"queue_client_state": map[string]any{
			"queue_enabled": true, "queue_is_empty": true, "queue_submit_mode": 2,
		},
		"aggregate_params": doubaoAggregate(model, effort, agentMode, modeID, deepThink),
	}
}

// doubaoConvInitExt 第一处模型/档位写入（reasoning_effort 是**字符串**）
func doubaoConvInitExt(model string, effort int, modeID string) map[string]any {
	out := map[string]any{
		"model_item_key":   model,
		"reasoning_effort": Itoa(effort),
		"mode_id":          modeID,
	}
	if doubaoIsTaskModel(model) {
		out["agent_task_param"] = map[string]any{
			"runtime_type":      2,
			"sandbox_auth_type": 1,
		}
	}
	return out
}

// doubaoModelConfig 第二处写入（reasoning_effort 是**数字**）
func doubaoModelConfig(model string, effort int) map[string]any {
	return map[string]any{
		"model_item_key":     model,
		"model_extra_params": doubaoModelExtra(model, effort),
		"reasoning_effort":   effort,
	}
}

// doubaoAggregate 第三处写入（model_item_key / agent_mode / reasoning_effort 全是字符串）
func doubaoAggregate(model string, effort, agentMode int, modeID string, deepThink int) map[string]any {
	return map[string]any{
		"mention_skill_list":  "[]",
		"mention_plugin_list": "[]",
		"mention_ext":         "[{}]",
		"conversation_mode":   doubaoConvMode(doubaoIsTaskModel(model), deepThink),
		"mode_id":             modeID,
		"model_item_key":      model,
		"agent_mode":          Itoa(agentMode),
		"reasoning_effort":    Itoa(effort),
		"provider_id":         "",
	}
}

// doubaoClientMeta 构造 client_meta 块
func doubaoClientMeta() map[string]any {
	return map[string]any{
		// 每轮新生成，只是本地幂等键，不参与续轮判定
		"local_conversation_id": "local_" + doubaoUUID(),
		// 首轮恒为空串：本协议不复用会话
		"conversation_id":    "",
		"bot_id":             DoubaoBotID,
		"last_section_id":    "",
		"last_message_index": nil, // null，不是 0
		"local_permissions": []any{
			map[string]any{"permission_name": "ACCESS_COARSE_LOCATION", "status": 1},
			map[string]any{"permission_name": "ACCESS_FINE_LOCATION", "status": 1},
			map[string]any{"permission_name": "ACCESS_BACKGROUND_LOCATION", "status": 1},
		},
	}
}

// doubaoExt 构造 ext 块（同名值全部字符串化，两个 JSON 字段双层编码）
func doubaoExt(agentMode, deepThink int) map[string]any {
	return map[string]any{
		"agent_mode":                    Itoa(agentMode),
		"use_deep_think":                Itoa(deepThink),
		"sub_conv_firstmet_type":        "1",
		"general_task_param":            `{"server_do_compare":true}`,
		"collection_id":                 "",
		"is_finish":                     "1",
		"conversation_init_option":      `{"need_ack_conversation":true}`,
		"commerce_credit_config_enable": "0",
	}
}

// doubaoUserMessage 构造唯一的用户消息（block_type 10000 = 文本块）
func doubaoUserMessage(prompt string) map[string]any {
	return map[string]any{
		"local_message_id": doubaoUUID(),
		"message_status":   0,
		"content_block": []any{
			map[string]any{
				"block_type":    10000,
				"block_id":      doubaoUUID(),
				"parent_id":     "",
				"meta_info":     []any{},
				"append_fields": []any{},
				"content": map[string]any{
					"text_block": map[string]any{
						"text":          prompt,
						"icon_url":      "",
						"icon_url_dark": "",
						"summary":       "",
					},
					"pc_event_block": "",
				},
			},
		},
	}
}
