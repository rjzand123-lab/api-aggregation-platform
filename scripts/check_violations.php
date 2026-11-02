<?php
/**
 * 检查文件长度和函数长度违规
 * 规则：单文件 ≤ 200 行、单函数 ≤ 50 行
 */

$violations = [];

// 扫描 PHP 文件
$phpFiles = glob_recursive('**/*.php');
foreach ($phpFiles as $file) {
    // 跳过 vendor、node_modules、测试文件
    if (strpos($file, 'vendor/') === 0 || strpos($file, 'node_modules/') === 0) {
        continue;
    }
    
    $lines = file($file);
    $lineCount = count($lines);
    
    // 检查文件长度
    if ($lineCount > 200) {
        $violations[] = [
            'type' => 'file_length',
            'file' => $file,
            'count' => $lineCount,
            'limit' => 200
        ];
    }
    
    // 检查函数长度（简单正则匹配）
    $content = file_get_contents($file);
    preg_match_all('/function\s+(\w+)\s*\([^)]*\)\s*\{/', $content, $matches, PREG_OFFSET_CAPTURE);
    
    foreach ($matches[1] as $i => $match) {
        $funcName = $match[0];
        $startPos = $match[1];
        
        // 找到对应的行号
        $startLine = substr_count(substr($content, 0, $startPos), "\n") + 1;
        
        // 简单估算函数结束位置（找匹配的 }）
        $braceCount = 0;
        $endPos = $startPos;
        $inString = false;
        $stringChar = '';
        
        for ($j = $startPos; $j < strlen($content); $j++) {
            $char = $content[$j];
            
            if ($inString) {
                if ($char === $stringChar && ($j === 0 || $content[$j-1] !== '\\')) {
                    $inString = false;
                }
                continue;
            }
            
            if ($char === '"' || $char === "'") {
                $inString = true;
                $stringChar = $char;
                continue;
            }
            
            if ($char === '{') {
                $braceCount++;
            } elseif ($char === '}') {
                $braceCount--;
                if ($braceCount === 0) {
                    $endPos = $j;
                    break;
                }
            }
        }
        
        $endLine = substr_count(substr($content, 0, $endPos), "\n") + 1;
        $funcLength = $endLine - $startLine + 1;
        
        if ($funcLength > 50) {
            $violations[] = [
                'type' => 'function_length',
                'file' => $file,
                'function' => $funcName,
                'start_line' => $startLine,
                'count' => $funcLength,
                'limit' => 50
            ];
        }
    }
}

// 扫描 JS 文件
$jsFiles = glob_recursive('static/**/*.js');
foreach ($jsFiles as $file) {
    $lines = file($file);
    $lineCount = count($lines);
    
    if ($lineCount > 200) {
        $violations[] = [
            'type' => 'file_length',
            'file' => $file,
            'count' => $lineCount,
            'limit' => 200
        ];
    }
}

// 扫描 CSS 文件
$cssFiles = glob_recursive('static/**/*.css');
foreach ($cssFiles as $file) {
    $lines = file($file);
    $lineCount = count($lines);
    
    if ($lineCount > 200) {
        $violations[] = [
            'type' => 'file_length',
            'file' => $file,
            'count' => $lineCount,
            'limit' => 200
        ];
    }
}

// 输出结果
echo "=== 违规清单 ===\n\n";

$fileViolations = array_filter($violations, fn($v) => $v['type'] === 'file_length');
$funcViolations = array_filter($violations, fn($v) => $v['type'] === 'function_length');

echo "文件长度违规 (" . count($fileViolations) . "):\n";
foreach ($fileViolations as $v) {
    echo "  {$v['file']}: {$v['count']} 行 (上限 {$v['limit']})\n";
}

echo "\n函数长度违规 (" . count($funcViolations) . "):\n";
foreach ($funcViolations as $v) {
    echo "  {$v['file']}:{$v['start_line']} function {$v['function']}(): {$v['count']} 行 (上限 {$v['limit']})\n";
}

echo "\n总计: " . count($violations) . " 项违规\n";

function glob_recursive($pattern) {
    $files = glob($pattern);
    return $files ?: [];
}
