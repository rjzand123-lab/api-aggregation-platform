/* ============================================================
   管理后台 · 内容安全 /「违规留证保留期与清理」块（admin-moderation-retention.js）

   ## 为什么单独一个文件

   2026-12-09 需求：「它居然不能清理」「落盘的话它不要批量占用」。
   这块与「违规记录表」是两件事：
     · 记录表读的是**已经判定过的证据内容**（谁、命中什么、请求体）
     · 这里管的是**这些证据占了多少磁盘、留多久、什么时候删**
   一个是内容视图，一个是容量与生命周期，改一个不该碰到另一个。

   同时 admin-moderation-cards.js 加完这块会越过 240 行死线，按职责拆比
   硬压行数合适。

   ## 默认 15 天的来历

   用户端《退款与申诉规则》正文写的是「收到封禁通知后 15 日内通过客服申诉」。
   证据留得比申诉期短，申诉时拿不出当时的请求；留得比它长是白占磁盘。
   所以保留期以申诉期为基准，改这个数必须同步改用户端规则正文。

   后端：GET  /api/admin.php?route=moderation_settings （disk 字段）
        POST /api/admin.php?route=moderation_retention_set
        POST /api/admin.php?route=moderation_purge
   依赖：common.js（App.esc）、api.js、admin-common.js
   ============================================================ */
'use strict';

const AdminModerationRetention = (() => {

  const T = App.esc;

  /** 字节数 → 可读体积（复用载荷视图的同一个函数，避免两处口径不同） */
  const sizeText = n => (typeof LogPayloadViewCore !== 'undefined'
    ? LogPayloadViewCore.sizeText(n)
    : (n >= 1048576 ? (n / 1048576).toFixed(2) + 'MB'
      : (n >= 1024 ? (n / 1024).toFixed(1) + 'KB' : n + 'B')));

  /**
   * 容量摘要 + 保留期设置 + 清理按钮
   * @param {object} disk moderation_settings 返回的 disk 字段
   */
  function html(disk) {
    const d = disk || {};
    const min = +d.min_days || 1;
    const max = +d.max_days || 3650;
    const def = +d.default_days || 15;
    const now = +d.retain_days || def;
    const usage = +d.files
      ? '已占 <b>' + sizeText(+d.bytes || 0) + '</b>（' + (+d.files) + ' 个文件 / '
        + (+d.days) + ' 天），最近一天 ' + T(d.latest_day || '') + ' 占 '
        + sizeText(+d.latest_bytes || 0) + '。'
      : '目录里还没有文件。';
    return `
      <div style="margin-top:16px;border-top:1px solid var(--line,#2b3446);padding-top:14px;">
        <b>留证占用与清理</b>
        <p style="margin:6px 0 12px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
          ${usage}<br>
          同一段对话的多次命中只留<b>最长的一份</b>请求体（后一轮必然包含前一轮的全部历史），
          所以「查看」打开的可能是同一会话更完整的那份，弹窗里会注明。<br>
          保留期默认 <b>${def} 天</b>，与用户端申诉期一致（规则写的是「15 日内可申诉」）。
          到期自动删除，也可以立刻清一次。
        </p>
        <div style="display:flex;gap:12px;flex-wrap:wrap;align-items:flex-end;">
          <div class="ff" style="max-width:220px;">
            <input type="number" id="mod-retain-days" min="${min}" max="${max}" step="1"
              value="${now}" placeholder=" ">
            <label>留证保留天数</label>
          </div>
          <button class="btn primary" type="button" id="mod-retain-save">保存保留期</button>
          <button class="btn ghost" type="button" id="mod-purge">立即按保留期清理一次</button>
          <span class="hint" id="mod-retain-msg" style="font-size:var(--fs-1, 11px);"></span>
        </div>
        <p class="sw-note" style="display:block;margin:8px 0 0;line-height:1.7;">
          允许范围 ${min} ~ ${max} 天。清理只删<b>过期整天</b>的目录，
          不动当天与未过期的证据；工单与申诉记录不受影响。
        </p>
      </div>`;
  }

  /**
   * 绑定保存与清理
   *
   * 两者刻意分开：保存是配置意图，清理是破坏性动作，必须各自确认一次。
   */
  function bind() {
    const saveBtn = document.getElementById('mod-retain-save');
    const purgeBtn = document.getElementById('mod-purge');
    const input = document.getElementById('mod-retain-days');
    const msg = document.getElementById('mod-retain-msg');
    if (!saveBtn || !input) return;
    const say = (text, bad) => {
      if (!msg) return;
      msg.textContent = text;
      msg.style.color = bad ? 'var(--red)' : 'var(--ink-dim)';
    };
    saveBtn.addEventListener('click', async () => {
      const days = parseInt(input.value, 10);
      if (!Number.isFinite(days)) { say('请填写整数天数', true); return; }
      saveBtn.disabled = true;
      try {
        const d = await Api.call('/api/admin.php?route=moderation_retention_set',
          { method: 'POST', body: { retain_days: days }, csrf: true });
        // 用后端回写的值刷新：越界被拒绝时用户能立刻看到真实生效值
        if (d && d.retain_days) input.value = d.retain_days;
        say('已保存');
      } catch (err) { say((err && err.message) || '保存失败', true); }
      finally { saveBtn.disabled = false; }
    });
    if (!purgeBtn) return;
    purgeBtn.addEventListener('click', async () => {
      const days = parseInt(input.value, 10);
      if (!Number.isFinite(days)) { say('请先填写整数天数', true); return; }
      if (!confirm('按「保留 ' + days + ' 天」删除更早的违规留证？\n'
        + '只删过期的整天目录，未过期的证据不动。此操作不可撤销。')) return;
      purgeBtn.disabled = true;
      try {
        const d = await Api.call('/api/admin.php?route=moderation_purge',
          { method: 'POST', body: { retain_days: days }, csrf: true });
        say('已清理 ' + (+((d || {}).deleted_files) || 0) + ' 个文件');
        // 磁盘数字已变，重载一次让统计与记录表同步
        setTimeout(() => location.reload(), 900);
      } catch (err) { say((err && err.message) || '清理失败', true); }
      finally { purgeBtn.disabled = false; }
    });
  }

  return { html, bind };
})();

// 同时挂到 window：页面里可能用 window.X 判断（与其它模块同一约定），
// 顶层 const 在浏览器里不会自动成为 window 属性。不挂的话
// window.X ? X.html() : '' 会静默渲染成空，页面空白且控制台无错误。
window.AdminModerationRetention = AdminModerationRetention;
