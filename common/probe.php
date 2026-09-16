<?php
/**
 * 上游探测：测试连接 / 余额查询 / 模型列表 / 能力解析（入口文件）
 * 拆分：probe-util.php 通用探测工具 · probe-models.php 模型列表与能力
 * 供 api/admin.php 与 api/user.php 复用
 */
declare(strict_types=1);

require_once __DIR__ . '/probe-util.php';
require_once __DIR__ . '/probe-models.php';
