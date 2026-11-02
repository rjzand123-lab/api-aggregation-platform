<?php
/**
 * OpenAI Responses 协议转换 - 请求转换
 * 把 responses 请求体转换为上游 chat/completions 请求体
 */
declare(strict_types=1);

function _responses_convert_input($input): array
{
    $messages = [];
    
    if (is_string($input)) {
        $messages[] = ['role' => 'user', 'content' => $input];
    } elseif (is_array($input)) {
        foreach ($input as $item) {
            if (!is_array($item)) {
                continue;
            }
            
            $itemType = $item['type'] ?? '';
            $hasRole = isset($item['role']);
            
            if ($itemType === 'message' || ($itemType === '' && $hasRole)) {
                $role = (string)($item['role'] ?? 'user');
                
                if ($role === 'developer') {
                    $role = 'system';
                }
                
                $content = $item['content'] ?? '';
                if (is_array($content)) {
                    $texts = [];
                    foreach ($content as $part) {
                        if (is_array($part)) {
                            $texts[] = (string)($part['text'] ?? '');
                        }
                    }
                    $content = implode("\n", array_filter($texts));
                }
                $content = (string)$content;
                
                if ($content !== '' || $role !== 'assistant') {
                    $messages[] = ['role' => $role, 'content' => $content];
                }
            } elseif (is_string($item)) {
                $messages[] = ['role' => 'user', 'content' => $item];
            }
        }
    }
    
    return $messages;
}

function _responses_forward_params(array &$chat, array $body): void
{
    foreach (['temperature', 'top_p', 'max_output_tokens', 'max_completion_tokens', 'stream', 'tools', 'tool_choice', 'stop', 'thinking', 'reasoning_effort', 'parallel_tool_calls', 'stream_options', 'metadata', 'store'] as $k) {
        if (array_key_exists($k, $body)) {
            $chat[$k === 'max_output_tokens' || $k === 'max_completion_tokens' ? 'max_tokens' : $k] = $body[$k];
        }
    }
}

/** 把 responses 请求体转换为上游 chat/completions 请求体 */
function responses_request_to_chat(array $body): array
{
    $chat = [
        'model'    => (string)($body['model'] ?? ''),
        'messages' => [],
    ];

    // instructions → system 消息
    $instructions = $body['instructions'] ?? null;
    if (is_string($instructions) && $instructions !== '') {
        $chat['messages'][] = ['role' => 'system', 'content' => $instructions];
    }

    // input 转换
    $chat['messages'] = array_merge($chat['messages'], _responses_convert_input($body['input'] ?? []));

    // 参数透传
    _responses_forward_params($chat, $body);

    // 空 messages 处理
    if (empty($chat['messages']) && !empty($chat['tools'])) {
        $chat['messages'] = [['role' => 'system', 'content' => '工具注册初始化']];
    } elseif (empty($chat['messages'])) {
        client_api_error('请求必须包含至少一条消息（input 字段不能为空）', 400, 'invalid_request_error');
    }

    return $chat;
}
