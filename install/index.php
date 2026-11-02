<?php
/**
 * 安装向导
 * 模式：
 *  - 未安装：环境检查 + 收集数据库配置 + 后台管理员账号（可测试连接）
 *  - 已安装：显示当前配置摘要，询问「重新安装(保留数据)」或「强制覆盖」
 * 拆分：_env-check.php 环境检查逻辑
 */
declare(strict_types=1);

// 内网 IP 白名单守卫：仅局域网私网段可访问安装向导（公网/回环来源一律 403）
require __DIR__ . '/_guard.php';

$lockFile = __DIR__ . '/install.lock';
$installed = is_file($lockFile);

$configFile = dirname(__DIR__) . '/common/config.php';
$configData = is_file($configFile) ? (require $configFile) : [];
$prev = $configData['db'] ?? [];
$hasConfig = !empty($configData['db']['name'] ?? '');

// ---------- 环境检查 ----------
require __DIR__ . '/_env-check.php';

// 安装页独立运行，不依赖 common/；h() 仅本页使用的 HTML 转义兜底
if (!function_exists('h')) {
    function h(mixed $s): string { return htmlspecialchars((string)$s, ENT_QUOTES, 'UTF-8'); }
}
?>
<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta http-equiv="Content-Security-Policy" content="frame-ancestors 'self'">
<title>API聚合网站 - 安装</title>
<style>
  * { box-sizing: border-box; margin: 0; padding: 0; }
  body { font-family: -apple-system, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif; background: #f5f6f8; color: #333; }
  .wrap { max-width: 600px; margin: 40px auto; padding: 0 16px; }
  .card { background: #fff; border-radius: 12px; box-shadow: 0 4px 20px rgba(0,0,0,.06); padding: 28px 32px; margin-bottom: 16px; }
  h1 { font-size: 21px; margin-bottom: 4px; }
  .sub { color: #888; font-size: 13px; margin-bottom: 20px; }
  .steps { display: flex; gap: 6px; font-size: 12px; color: #9ca3af; margin-bottom: 20px; }
  .steps b { color: #2b5fd9; }
  .mode { background: #f0f4ff; border: 1px solid #d6e2ff; border-radius: 8px; padding: 12px 16px; margin-bottom: 18px; font-size: 13px; }
  .mode b { color: #2b5fd9; }
  label { display: block; font-size: 13px; font-weight: 600; margin: 14px 0 6px; }
  input, select { width: 100%; padding: 10px 12px; border: 1px solid #d9dde3; border-radius: 8px; font-size: 14px; outline: none; background:#fff; }
  input:focus, select:focus { border-color: #4a7dff; box-shadow: 0 0 0 3px rgba(74,125,255,.12); }
  .row { display: flex; gap: 12px; }
  .row > div { flex: 1; }
  .hint { font-size: 12px; color: #999; margin-top: 4px; }
  .btn { display: inline-block; margin-top: 22px; padding: 11px 20px; background: #2b5fd9; color: #fff; border: 0; border-radius: 8px; font-size: 15px; font-weight: 600; cursor: pointer; }
  .btn:hover { background: #1e4fc0; }
  .btn.ghost { background: #fff; color: #374151; border: 1px solid #d1d5db; font-weight: 500; }
  .btn.ghost:hover { background: #f3f4f6; }
  .err { background: #fff2f0; border: 1px solid #ffccc7; color: #cf1322; border-radius: 8px; padding: 10px 14px; font-size: 13px; margin-bottom: 16px; }
  .ok { background: #f6ffed; border: 1px solid #b7eb8f; color: #389e0d; border-radius: 8px; padding: 10px 14px; font-size: 13px; margin-bottom: 16px; }
  .env-table { width: 100%; border-collapse: collapse; font-size: 13px; }
  .env-table td { padding: 7px 10px; border-bottom: 1px solid #f0f1f3; }
  .env-table .yes { color: #16a34a; font-weight: 700; }
  .env-table .no { color: #dc2626; font-weight: 700; }
  .env-warn { background: #fffbeb; border: 1px solid #fde68a; color: #92400e; border-radius: 8px; padding: 8px 12px; font-size: 12px; margin-top: 10px; }
  .test-result { margin-top: 10px; font-size: 13px; border-radius: 8px; padding: 8px 12px; display: none; }
  .test-result.ok { background:#f6ffed; border:1px solid #b7eb8f; color:#389e0d; display:block; }
  .test-result.err { background:#fff2f0; border:1px solid #ffccc7; color:#cf1322; display:block; }
  .summary { font-size: 13px; line-height: 1.9; margin-bottom: 16px; }
  .summary b { color: #1f2937; }
  a.link { color: #2b5fd9; text-decoration: none; }
</style>
</head>
<body>
<div class="wrap">
<div class="card">
  <h1>API 聚合网站安装</h1>
  <div class="sub">把多个 AI API 源统一成一个 OpenAI 兼容接口，自用</div>
  <div class="steps">① 环境检查 → ② 数据库 → ③ 管理员 → ④ 完成</div>

  <?php if (isset($_GET['err'])): ?>
    <div class="err"><?= h($_GET['err']) ?></div>
  <?php elseif (isset($_GET['ok'])): ?>
    <div class="ok">✅ 安装成功！
      <ul style="margin:8px 0 0 18px;">
        <li>后台入口：<a class="link" href="/admin/index.php">/admin/index.php</a>（用刚才设置的管理员账号登录；目录可自行改名，如改为 <code>xyz</code> 则入口为 <code>/xyz/index.php</code>，代码无需改动）</li>
        <li>API 地址：<code>/v1</code>，密钥在后台「密钥」页创建</li>
        <li>安全提醒：<b>请立即删除或改名 <code>install/</code> 目录</b>，防止他人重装。</li>
      </ul>
    </div>
  <?php endif; ?>

  <?php if ($installed): ?>
    <div class="mode">检测到已安装</div>
    <div class="summary">
      当前配置摘要：<br>
      · 数据库：<b><?= h((string)($configData['db']['name'] ?? '-')) ?></b>（<?= h((string)($configData['db']['host'] ?? '-')) ?>）<br>
      · 版本：<b><?= h((string)($configData['version'] ?? '1.0.0')) ?></b><br>
      · 后台：<a class="link" href="/admin/index.php">/admin/index.php</a>（目录可自行改名，代码无需改动） · API 地址：<code>/v1</code>
    </div>
    <form method="post" action="do.php">
      <label>安装模式</label>
      <select name="mode">
        <option value="upgrade">🔧 重新安装（保留现有数据，补充/更新表结构）</option>
        <option value="fresh">🗑️  强制覆盖（清空所有数据，重新初始化）</option>
      </select>
      <div class="hint">覆盖前建议先备份数据库。重新安装会沿用现有数据库配置和管理员账号（如需修改，先在 <code>common/config.php</code> 中改）。</div>
      <button class="btn" type="submit">开始安装</button>
    </form>
  <?php else: ?>

  <!-- ① 环境检查 -->
  <div class="card" style="padding:20px 24px;">
    <b style="font-size:14px;">环境检查</b>
    <table class="env-table" style="margin-top:10px;">
      <?php foreach ($env as $e): ?>
        <tr>
          <td><?= h($e['label']) ?></td>
          <td class="<?= $e['ok'] ? 'yes' : 'no' ?>"><?= $e['ok'] ? '✓' : '✗' ?></td>
          <td class="muted" style="color:#9ca3af;"><?= h($e['detail']) ?></td>
        </tr>
      <?php endforeach; ?>
    </table>
    <?php if (!$envAllOk): ?>
      <div class="env-warn">⚠️ 存在未通过的检查项，请先解决再安装（扩展需在主机控制台开启，目录权限可在面板设置）。</div>
    <?php endif; ?>
  </div>

  <!-- ②③ 表单 -->
  <form method="post" action="do.php" id="install-form">
    <input type="hidden" name="mode" value="upgrade">
    <b style="font-size:14px;">数据库配置</b>
    <label>数据库主机</label>
    <input name="db_host" value="<?= h($hasConfig ? ($prev['host'] ?? 'localhost') : 'localhost') ?>" placeholder="localhost" required>
    <div class="row">
      <div>
        <label>端口</label>
        <input name="db_port" type="number" value="<?= h($hasConfig ? ($prev['port'] ?? 3306) : 3306) ?>" required>
      </div>
      <div>
        <label>数据库名</label>
        <input name="db_name" value="<?= h($hasConfig ? ($prev['name'] ?? '') : 'api_gateway') ?>" placeholder="api_gateway" required>
      </div>
    </div>
    <label>数据库账号</label>
    <input name="db_user" value="<?= h($hasConfig ? ($prev['user'] ?? '') : '') ?>" required>
    <label>数据库密码</label>
    <input name="db_pass" type="password" value="" placeholder="留空表示无密码">
    <button type="button" class="btn ghost" id="btn-test" style="margin-top:14px;">测试连接</button>
    <div class="test-result" id="test-result"></div>

    <div style="height:1px;background:#eef0f3;margin:22px 0;"></div>
    <b style="font-size:14px;">后台管理员</b>
    <div class="row">
      <div>
        <label>账号</label>
        <input name="admin_user" value="admin" required>
      </div>
      <div>
        <label>密码（至少6位）</label>
        <input name="admin_pass" type="password" required>
      </div>
    </div>
    <label>确认密码</label>
    <input name="admin_pass2" type="password" required>

    <button class="btn" type="submit" <?= $envAllOk ? '' : 'disabled style="opacity:.5"' ?>>开始安装</button>
  </form>
  <?php endif; ?>
</div>
</div>

<script>
document.getElementById('btn-test')?.addEventListener('click', function () {
  var form = document.getElementById('install-form');
  var btn = this, box = document.getElementById('test-result');
  btn.disabled = true; btn.textContent = '测试中…';
  box.className = 'test-result'; box.textContent = '';
  var data = new FormData();
  data.append('db_host', form.db_host.value);
  data.append('db_port', form.db_port.value);
  data.append('db_name', form.db_name.value);
  data.append('db_user', form.db_user.value);
  data.append('db_pass', form.db_pass.value);
  fetch('do.php?action=test', { method: 'POST', body: data })
    .then(function (r) { return r.json(); })
    .then(function (j) {
      box.className = 'test-result ' + (j.ok ? 'ok' : 'err');
      box.textContent = j.ok ? '✅ ' + j.message : '❌ ' + j.message;
    })
    .catch(function () {
      box.className = 'test-result err';
      box.textContent = '❌ 无法连接到安装程序，请检查服务是否正常';
    })
    .finally(function () { btn.disabled = false; btn.textContent = '测试连接'; });
});
</script>
</body>
</html>
