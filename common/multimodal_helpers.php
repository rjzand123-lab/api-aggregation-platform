<?php
/**
 * 多模态内容检测函数
 */
declare(strict_types=1);

/**
 * 请求体是否包含图片/音频/文件等多模态内容（chat/completions 与 responses 双协议）。
 * 用于「该模型不支持视觉时」提前拦截，避免把附件原样转发给纯文本上游换来隐晦的 400。
 */
function body_has_multimodal(array $body): bool
{
    return chat_messages_have_multimodal($body['messages'] ?? null)
        || responses_input_has_multimodal($body['input'] ?? null);
}

/** chat/completions：messages[].content 数组里出现非 text 的 part */
function chat_messages_have_multimodal(mixed $msgs): bool
{
    if (!is_array($msgs)) {
        return false;
    }
    foreach ($msgs as $m) {
        if (!is_array($m)) {
            continue;
        }
        $content = $m['content'] ?? null;
        if (!is_array($content)) {
            continue;
        }
        foreach ($content as $part) {
            if (!is_array($part)) {
                continue;
            }
            $t = (string)($part['type'] ?? 'text');
            if ($t !== 'text') {
                return true;
            }
        }
    }
    return false;
}

/** responses：input 数组（message 项的内容 part，或直接的多模态 item） */
function responses_input_has_multimodal(mixed $input): bool
{
    if (!is_array($input)) {
        return false;
    }
    foreach ($input as $item) {
        if (!is_array($item)) {
            continue;
        }
        $t = (string)($item['type'] ?? '');
        if ($t === 'message') {
            $content = $item['content'] ?? null;
            if (!is_array($content)) {
                continue;
            }
            foreach ($content as $part) {
                if (!is_array($part)) {
                    continue;
                }
                $pt = (string)($part['type'] ?? '');
                // input_text（用户输入）、output_text（助手输出）、text 都是纯文本，不是多模态
                if (!in_array($pt, ['', 'input_text', 'output_text', 'text'], true)) {
                    return true;
                }
            }
        } elseif (in_array($t, ['image_file', 'input_file', 'file_search_call', 'code_interpreter_call'], true)) {
            // 明确的多模态类型才返回 true
            return true;
        }
    }
    return false;
}
