<?php
/**
 * CSRF 安全函数
 */
declare(strict_types=1);

/** 生成/获取会话 CSRF token */
function csrf_token(): string
{
    if (empty($_SESSION['csrf'])) {
        $_SESSION['csrf'] = bin2hex(random_bytes(16));
    }
    return $_SESSION['csrf'];
}

/** 校验 POST 表单 CSRF token（HTML 表单时代残留，当前前后端分离走 api_csrf()，已无调用方） */
