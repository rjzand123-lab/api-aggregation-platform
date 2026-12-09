/* ============================================================
   管理后台 · 内容安全 / 两张卡片（admin-moderation-cards.js）
   职责：检测配置卡 + 违规记录表，纯 HTML 生成 + 保存绑定，不关心放在哪个页面。

   ## 为什么卡片与页面装配分成两个文件

   2026-12-08 从「系统设置」搬到独立页时，卡片本身一行都不用改——它只产出
   HTML、只按 id 绑定，页面长什么样由调用方决定。把「装配」也写进来，
   下次再搬（比如并进别的页）就得连卡片一起动。

   配置项：检测范围（全站 / 指定源 / 指定源+档位）、上游账号白名单、
   命中是否自动封禁、基线（免费日额度 + 麦块）是否常开、违规封禁的违约金比例。

   后端：GET  /api/admin.php?route=moderation_settings
        GET  /api/admin.php?route=moderation_records
        POST /api/admin.php?route=moderation_set
   依赖：common.js（App.esc）、api.js、admin-common.js
   ============================================================ */
'use strict';

const AdminModerationCards = (() => {

  const T = App.esc;
  /** 字节数 → 可读体积（复用载荷视图的同一个函数，避免两处口径不同） */
  const sizeText = n => (typeof LogPayloadViewCore !== 'undefined'
    ? LogPayloadViewCore.sizeText(n)
    : (n >= 1048576 ? (n / 1048576).toFixed(2) + 'MB' : (n >= 1024 ? (n / 1024).toFixed(1) + 'KB' : n + 'B')));

  /** 档位选项：与后端 tier 位掩码一致（bit0 初级 … bit3 最高） */
  const TIERS = [[1, '初级'], [2, '中级'], [4, '高级'], [8, '最高']];

  /** 配置卡 */
  function card(md) {
    const mask = +md.tier_mask || 0;
    const tierBoxes = TIERS.map(([bit, name]) =>
      '<label style="display:inline-flex;align-items:center;gap:5px;margin:0 14px 0 0;">'
      + '<input type="checkbox" name="tier_mask" value="' + bit + '"'
      + (mask & bit ? ' checked' : '') + '>' + name + '</label>').join('');
    const cats = (md.categories || []).map(c => T(c.name)).join(' / ');
    return `
    <div class="card">
      <b>内容安全检测</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        在<b>发往上游之前</b>同步检查最近 6 条消息，命中即拦下、把<b>完整请求落盘</b>并按下面的设置封禁账号。
        检测是纯本地字符串规则（${+md.rule_count || 0} 条），不额外调用模型，毫秒级完成。
        覆盖三类：${cats || '人机恋 / 破甲 / 用 AI 做违法的事'}。
      </p>
      <form id="moderation-form" style="display:grid;gap:14px;">
        <div class="ff">
          <select name="level">
            <option value="0" ${+md.level === 0 ? 'selected' : ''}>0 · 关闭全站检测（基线仍然生效）</option>
            <option value="1" ${+md.level === 1 ? 'selected' : ''}>1 · 全站：所有请求都检查</option>
            <option value="2" ${+md.level === 2 ? 'selected' : ''}>2 · 只检查下面列出的源</option>
            <option value="3" ${+md.level === 3 ? 'selected' : ''}>3 · 只检查下面列出的源的指定档位</option>
          </select>
          <label>检测范围</label>
        </div>
        <div class="ff">
          <input type="text" name="source_ids" value="${T((md.source_ids || []).join(','))}" placeholder=" ">
          <label>源 ID 列表（逗号分隔，范围 2/3 生效）</label>
        </div>
        <div>
          <div style="font-size:var(--fs-1, 11px);color:var(--ink-dim);margin-bottom:6px;">
            档位（范围 3 生效，全不勾 = 该源的四个档位都查）
          </div>
          <div>${tierBoxes}</div>
        </div>
        <div class="ff">
          <input type="text" name="key_ids" value="${T((md.key_ids || []).join(','))}" placeholder=" ">
          <label>上游账号 ID 列表（逗号分隔，留空 = 该源全部账号）</label>
        </div>
        <div style="display:flex;gap:20px;flex-wrap:wrap;align-items:center;">
          <label style="display:inline-flex;align-items:center;gap:6px;margin:0;">
            <input type="checkbox" name="auto_ban" ${+md.auto_ban ? 'checked' : ''}>
            命中即封禁账号（踢掉全部会话）
          </label>
          <label style="display:inline-flex;align-items:center;gap:6px;margin:0;">
            <input type="checkbox" name="baseline" ${+md.baseline ? 'checked' : ''}>
            基线必查：每日免费额度包 + 麦块上游
          </label>
        </div>
        <p class="sw-note" style="display:block;margin:0;line-height:1.7;">
          <b>基线不受「检测范围」影响。</b>即使把它设成 0（关闭全站），只要基线开关是开的，
          「用了每日免费额度」和「走麦块上游」的调用照样检查——这是需求方明确要求的默认行为。
        </p>
        <div>
          <div class="ff" style="max-width:280px;">
            <input type="number" name="refund_violation_pct" min="0" max="30" step="1"
                   value="${+md.refund_violation_pct || 0}" placeholder=" ">
            <label>违规封禁时扣的违约金（未用余额的 %）</label>
          </div>
          <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">
            口径：<b>已消耗的额度不退，未消耗的付费额度仍可退，另按未用余额扣这笔违约金</b>。<br>
            默认 20%，<b>上限 30%</b>。不能写成「一律不退」——那属于无效格式条款
            （民法典第 497 条），且违反《合同行政监督管理办法》第 7/8 条，
            罚则最高 30 万元。改这个数要同步改购买页的退款规则正文。
          </p>
        </div>
        <div>
          <button class="btn primary" type="submit">保存检测设置</button>
          <span class="muted" style="margin-left:10px;font-size:var(--fs-1, 11px);">
            累计拦截 ${+((md.stats || {}).blocked || 0)} 次
          </span>
        </div>
      </form>
      <p class="sw-note" style="display:block;margin:10px 0 0;line-height:1.7;">
        拦截文案（用户看到的就是这句）：<br>
        <span style="color:var(--ink-dim);">${T(md.block_message || '')}</span>
      </p>
    </div>`;
  }

  // 最近一次渲染的记录数组：「查看」按钮按 data-mod-idx 回取整条记录
  // （命中词、分数、IP 等摘要字段不必再重复塞进每个 data-* 属性）。
  let lastRecords = [];

  /**
   * 违规记录（按「一类问题」合并展示）
   *
   * ## 为什么要合并
   *
   * 2026-12-09 一天落了 499 条记录，去重后只剩 16 种命中组合：
   * 同一个组合被记了 116 次、144 次。逐条列出来，管理员看到的是一屏
   * 长得一模一样的字，既看不出「哪类问题最常出现」，也翻不到想找的那条。
   *
   * 合并键 = 用户 + 是否拦截 + 规则组合。合并后显示出现次数与首末时间，
   * 点「查看」打开的是**最近一次**的请求体——那一份就足以判断这类问题。
   *
   * 原始逐条记录仍然保留（records），「查看」按 idx 回取合并组里的最近一条。
   */
  function recordsCard(rs) {
    const groups = (rs.groups || []);
    lastRecords = groups;
    const st = rs.grouped || {};
    const rows = groups.length ? groups.map((g, i) => {
      const who = T(g.username || ('#' + (g.user_id || 0)));
      const what = T((g.labels || []).join('、'));
      // 只呈现确凿拦截（2026-12-09）：可疑档已取消，不再有「疑似」标签
      const tag = '<span class="badge err sm">已拦截</span>';
      const cnt = (+g.count || 1) > 1
        ? '<b>' + (+g.count) + '</b> 次'
        : '1 次';
      const skel = (g.skeleton || []).length
        ? '<br><span class="muted" style="font-size:var(--fs-1, 11px);">骨架：'
          + T((g.skeleton || []).join('、')) + '</span>'
        : '';
      // 可查看的请求体个数：同一会话合并后多条记录指向同一个文件，去重后才算数
      const nFiles = (g.payload_files || []).length || (g.payload_file ? 1 : 0);
      const more = nFiles > 1
        ? '<br><span class="muted" style="font-size:var(--fs-1, 11px);">共 ' + nFiles + ' 份可看</span>'
        : '';
      return '<tr><td>' + cnt + '</td><td>' + who + '</td><td>' + tag + '</td>'
        + '<td class="mono">' + what + skel + '</td>'
        + '<td class="mono">' + T(g.first_time || '') + '<br>'
        + T(g.last_time || '') + '</td>'
        + '<td class="mono">' + T(g.model || '') + '</td>'
        + '<td>' + (g.payload_file
          ? '<button class="btn sm ghost" type="button" data-mod-file="' + T(g.payload_file)
            + '" data-mod-idx="' + i + '">查看</button>' + more
          : '<span class="muted">—</span>') + '</td></tr>';
    }).join('') : '<tr><td colspan="7" class="empty">还没有违规记录</td></tr>';
    const disk = rs.disk || {};
    const diskLine = +disk.files
      ? '已占 <b>' + sizeText(+disk.bytes || 0) + '</b>（' + (+disk.files) + ' 个文件 / '
        + (+disk.days) + ' 天），最近一天 ' + T(disk.latest_day || '')
        + ' 占 ' + sizeText(+disk.latest_bytes || 0) + '。'
      : '目录里还没有文件。';
    return `
    <div class="card">
      <b>违规记录（按一类问题合并）</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        ${groups.length} 类问题，共拦截 ${+(st.records || 0)} 次。<br>
        同一个人命中同一组规则，合并成一行并显示次数——不再一人一屏。<br>
        ${diskLine}<br>
        同一段对话的多次命中只留<b>最长的一份</b>请求体（后一轮必然包含前一轮的全部历史），
        「查看」打开的可能是同一会话更完整的那份，会注明。<br>
        保留期默认 <b>${+disk.default_days || 15} 天</b>，与用户端申诉期一致；
        到期自动删除，也可以立刻清一次。
      </p>
      <table>
        <tr><th style="width:70px;">次数</th><th style="width:110px;">用户</th>
        <th style="width:80px;">结果</th><th>命中规则</th>
        <th style="width:150px;">首次 / 最近</th><th style="width:110px;">模型</th>
        <th style="width:70px;">操作</th></tr>
        ${rows}
      </table>
      ${typeof AdminModerationRetention !== 'undefined' ? AdminModerationRetention.html(disk) : ''}
    </div>`;
  }

  /**
  /** 保存：范围 / 白名单 / 两个开关一次提交 */
  function bind() {
    // 违规记录的「查看」按钮：按 data-mod-idx 回取整条记录（含命中词），
    // 再交给弹窗读请求体。组件缺失时明确提示，不静默无反应。
    document.querySelectorAll('[data-mod-file]').forEach(btn => {
      btn.addEventListener('click', () => {
        if (typeof AdminModerationRecordModal === 'undefined') {
          App.flash('查看组件未加载，请刷新页面', true);
          return;
        }
        AdminModerationRecordModal.open(btn.dataset.modFile, lastRecords[+btn.dataset.modIdx] || {});
      });
    });
    if (typeof AdminModerationRetention !== 'undefined') AdminModerationRetention.bind();
    const form = document.getElementById('moderation-form');
    if (!form) return;
    form.addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      let mask = 0;
      f.querySelectorAll('input[name="tier_mask"]').forEach(b => { if (b.checked) mask |= +b.value; });
      const body = {
        level: +(f.elements.namedItem('level').value || 0),
        source_ids: (f.elements.namedItem('source_ids').value || '').trim(),
        key_ids: (f.elements.namedItem('key_ids').value || '').trim(),
        tier_mask: mask,
        auto_ban: f.elements.namedItem('auto_ban').checked ? 1 : 0,
        baseline: f.elements.namedItem('baseline').checked ? 1 : 0,
        refund_violation_pct: +(f.elements.namedItem('refund_violation_pct').value || 0),
      };
      try {
        await Api.call('/api/admin.php?route=moderation_set', { method: 'POST', body, csrf: true });
        App.flash('已保存');
      } catch (err) { AdminCommon.apiErr(err); }
    });
  }

  return { card, recordsCard, bind };
})();