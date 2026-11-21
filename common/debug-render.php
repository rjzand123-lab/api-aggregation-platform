<?php
/**
 * 调试浮层渲染（仅供 common/debug.php 在 DEBUG 开启且为 HTML 页面时调用）
 *
 * 职责：把收集到的错误渲染成页面右下角的小浮层。
 * 独立成文件的原因：渲染与收集职责分离，且浮层只在调试时使用，按需加载。
 *
 * 视觉约定（ui-conventions）：浅色底 + 深色字，正文与背景强对比；
 * 不用紫色，不用深色主题，避免与业务页面同色调看不清。
 */
declare(strict_types=1);

/** 单个错误条目渲染为一行明细 */
function debug_floater_row(array $one): string
{
    $level = (string)($one['level'] ?? 'ERROR');
    $msg   = (string)($one['msg'] ?? '');
    $file  = (string)($one['file'] ?? '');
    $line  = (int)($one['line'] ?? 0);
    $trace = trim((string)($one['trace'] ?? ''));

    $esc = static function (string $s): string {
        return htmlspecialchars($s, ENT_QUOTES | ENT_SUBSTITUTE, 'UTF-8');
    };
    $isFatal = in_array($level, ['FATAL', 'EXCEPTION'], true);
    $badgeBg = $isFatal ? '#b3261e' : '#8a5a00';

    $out  = '<div style="padding:8px 0;border-top:1px solid #e2e6ee;">';
    $out .= '<div style="display:flex;gap:8px;align-items:baseline;flex-wrap:wrap;">';
    $out .= '<span style="font:600 11px/1.4 ui-monospace,Menlo,Consolas,monospace;color:#fff;background:' . $badgeBg . ';padding:2px 7px;border-radius:4px;">' . $esc($level) . '</span>';
    $out .= '<span style="font:13px/1.5 ui-monospace,Menlo,Consolas,monospace;color:#1a1f2b;word-break:break-word;">' . $esc($msg) . '</span>';
    $out .= '</div>';
    if ($file !== '') {
        $out .= '<div style="margin-top:5px;font:12px/1.5 ui-monospace,Menlo,Consolas,monospace;color:#42506b;word-break:break-all;">' . $esc($file) . ($line > 0 ? ':' . $line : '') . '</div>';
    }
    if ($trace !== '') {
        $out .= '<details style="margin-top:6px;"><summary style="cursor:pointer;font-size:12px;color:#2b5bd7;">堆栈</summary>';
        $out .= '<pre style="margin:6px 0 0;padding:8px;background:#f5f7fb;border:1px solid #e2e6ee;border-radius:6px;font:11.5px/1.5 ui-monospace,Menlo,Consolas,monospace;color:#1a1f2b;max-height:180px;overflow:auto;white-space:pre-wrap;">' . $esc($trace) . '</pre>';
        $out .= '</details>';
    }
    $out .= '</div>';
    return $out;
}

/**
 * 浮层整体 HTML。可折叠，默认展开；浮层自身不拦截页面点击（除折叠按钮外）。
 * @param array<int,array<string,mixed>> $errors
 */
function debug_floater_html(array $errors): string
{
    $count = count($errors);
    $rows  = '';
    foreach ($errors as $one) {
        if (!is_array($one)) {
            continue;
        }
        $rows .= debug_floater_row($one);
    }

    $html  = '<div id="dsh-debug-floater" style="position:fixed;right:16px;bottom:16px;z-index:2147483647;width:min(560px,calc(100vw - 32px));max-height:60vh;display:flex;flex-direction:column;background:#ffffff;border:1px solid #c9d1e0;border-radius:12px;box-shadow:0 10px 30px rgba(16,24,40,.18);color:#1a1f2b;pointer-events:auto;">';
    $html .= '<div style="display:flex;align-items:center;gap:8px;padding:10px 12px;border-bottom:1px solid #e2e6ee;background:#f7f9fc;border-radius:12px 12px 0 0;">';
    $html .= '<span style="font:700 13px/1.4 system-ui,-apple-system,\'Segoe UI\',sans-serif;color:#1a1f2b;">调试信息</span>';
    $html .= '<span style="font:12px/1.4 system-ui,sans-serif;color:#42506b;">共 ' . $count . ' 条 · DEBUG 已开启</span>';
    $html .= '<button type="button" id="dsh-debug-toggle" style="margin-left:auto;border:1px solid #c9d1e0;background:#fff;color:#1a1f2b;border-radius:6px;padding:3px 9px;font-size:12px;cursor:pointer;">收起</button>';
    $html .= '</div>';
    $html .= '<div id="dsh-debug-body" style="padding:6px 12px 10px;overflow:auto;font-family:system-ui,sans-serif;font-size:13px;">' . $rows . '</div>';
    $html .= '<div style="padding:7px 12px;border-top:1px solid #e2e6ee;font:11.5px/1.5 system-ui,sans-serif;color:#42506b;">关闭请到 后台 → 系统设置 → 调试模式，或删除 runtime/debug.on</div>';
    $html .= '<script>(function(){var b=document.getElementById("dsh-debug-body"),t=document.getElementById("dsh-debug-toggle");'
           . 'if(!b||!t)return;t.addEventListener("click",function(){var on=b.style.display!=="none";'
           . 'b.style.display=on?"none":"";t.textContent=on?"展开":"收起";});})();</script>';
    $html .= '</div>';
    return $html;
}
