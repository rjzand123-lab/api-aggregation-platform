<?php
/**
 * 费率规则初始化脚本
 * 为免费模型填充官方同等价位的付费模型定价
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/bootstrap.php';

echo "开始初始化费率规则...\n";

// 读取SQL文件
$sqlFile = __DIR__ . '/seed-prices.sql';
if (!file_exists($sqlFile)) {
    die("错误：SQL文件不存在\n");
}

$sql = file_get_contents($sqlFile);

// 分割SQL语句（按分号分割）
$statements = array_filter(
    array_map('trim', explode(';', $sql)),
    function($stmt) {
        return !empty($stmt) && !preg_match('/^--/', $stmt);
    }
);

$db = db();
$success = 0;
$failed = 0;

foreach ($statements as $statement) {
    // 跳过注释行和空行
    if (empty(trim($statement)) || strpos(trim($statement), '--') === 0) {
        continue;
    }
    
    try {
        $db->exec($statement);
        $success++;
    } catch (Exception $e) {
        echo "执行失败: " . substr($statement, 0, 100) . "...\n";
        echo "错误信息: " . $e->getMessage() . "\n";
        $failed++;
    }
}

echo "\n完成！成功: {$success}, 失败: {$failed}\n";

// 显示当前费率规则
echo "\n当前费率规则列表:\n";
echo str_repeat('-', 120) . "\n";
printf("%-4s %-20s %-30s %-12s %-12s %-12s %-6s %s\n", 
    'ID', '适用范围', '模型', '输入(元/百万)', '输出(元/百万)', '缓存(元/百万)', '状态', '备注');
echo str_repeat('-', 120) . "\n";

$rows = $db->query(
    'SELECT p.*, s.name AS source_name FROM price_rules p
     LEFT JOIN api_sources s ON s.id = p.source_id
     ORDER BY (p.source_id IS NULL) ASC, p.source_id ASC, p.model ASC'
)->fetchAll();

foreach ($rows as $r) {
    $scope = $r['source_id'] === null ? '全站默认' : ($r['source_name'] ?? "源#{$r['source_id']}");
    $status = $r['enabled'] ? '启用' : '停用';
    printf("%-4d %-20s %-30s %-12.4f %-12.4f %-12.4f %-6s %s\n",
        $r['id'],
        mb_substr($scope, 0, 20, 'UTF-8'),
        mb_substr($r['model'], 0, 30, 'UTF-8'),
        (float)$r['input_price'],
        (float)$r['output_price'],
        (float)$r['cached_price'],
        $status,
        mb_substr($r['remark'] ?? '', 0, 30, 'UTF-8')
    );
}

echo str_repeat('-', 120) . "\n";
echo "共 " . count($rows) . " 条费率规则\n";
