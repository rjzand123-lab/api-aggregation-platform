<?php
/**
 * 协议转换：responses / anthropic → chat 格式
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/responses.php';
require_once __DIR__ . '/../common/anthropic.php';

function convert_to_chat_format(array $body, string $route, bool $isAnthropic): array
{
    if ($route === '/responses') {
        return responses_request_to_chat($body);
    } elseif ($isAnthropic) {
        return anthropic_request_to_chat($body);
    }
    
    return $body;
}

function validate_messages(array $messages, array $body): void
{
    // 处理空 messages：有 tools 时自动注入系统消息
    if (empty($messages) && !empty($body['tools'])) {
        $body['messages'] = [['role' => 'system', 'content' => '工具注册初始化']];
    } elseif (empty($messages)) {
        client_api_error('请求必须包含至少一条消息', 400, 'invalid_request_error');
    }
}
