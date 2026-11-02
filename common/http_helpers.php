<?php
/**
 * HTTP / 响应辅助函数
 */
declare(strict_types=1);

/** 输出 JSON 并结束 */
function json_out(mixed $data, int $code = 200): never
{
    http_response_code($code);
    header('Content-Type: application/json; charset=utf-8');
    echo json_encode($data, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    exit;
}

/**
 * 站内跳转：目标必须是白名单内的本地路径（杜绝开放重定向）。
 * 后台目录名动态识别：以「当前脚本所在目录」作为后台目录，改目录名即可换后台入口，无需改代码。
 * 用 HTTP 303 + HTML meta refresh 实现（不使用 Location 头）。
 */
function go_local(string $path): never
{
    // 相对路径 → 解析为当前脚本所在目录下的绝对路径（后台/用户端页面通用）
    if ($path !== '' && $path[0] !== '/') {
        $dir = trim(dirname((string)($_SERVER['SCRIPT_NAME'] ?? '')), '/');
        $path = ($dir === '' || $dir === '.') ? '/' . $path : '/' . $dir . '/' . $path;
    }
    // 白名单：后台目录名取当前脚本所在目录（改名即生效）；用户端路径固定
    $adminDir  = trim(dirname((string)($_SERVER['SCRIPT_NAME'] ?? '')), '/');
    $adminPages = ['index.php', 'login.html', 'dashboard.html', 'sources.html', 'keys.html', 'users.html', 'logs.html', 'proxy.html', 'panel.html', 'billing.html', 'prices.html', 'redeem.html'];
    $userPages  = ['index.html', 'tokens.html', 'keys.html', 'sources.html', 'panel.html', 'login.html', 'wallet.html'];
    $allowed = ['/', '/install/index.php'];
    if ($adminDir !== '' && $adminDir !== '.') {
        foreach ($adminPages as $p) { $allowed[] = '/' . $adminDir . '/' . $p; }
    }
    foreach ($userPages as $p) { $allowed[] = '/user/' . $p; }
    if (!in_array($path, $allowed, true)) {
        $path = '/';
    }
    http_response_code(303);
    $safe = htmlspecialchars($path, ENT_QUOTES, 'UTF-8');
    echo '<!DOCTYPE html><html lang="zh-CN"><head><meta charset="UTF-8">'
       . '<meta http-equiv="refresh" content="0;url=' . $safe . '"></head>'
       . '<body style="font-family:sans-serif;padding:40px;text-align:center;">正在跳转，若未跳转请<a href="' . $safe . '">点击这里</a>。</body></html>';
    exit;
}

/** 输出 OpenAI 风格错误 JSON（client_api_error 的兜底出口；chat/responses 客户端走这里） */
function api_error(string $message, int $code = 400, string $type = 'invalid_request_error'): never
{
    json_out([
        'error' => [
            'message' => $message,
            'type'    => $type,
            'code'    => $code,
        ],
    ], $code);
}

/** HTML 转义（后台输出用） */
function h(mixed $s): string
{
    return htmlspecialchars((string)$s, ENT_QUOTES, 'UTF-8');
}
