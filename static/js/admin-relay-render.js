/* ============================================================
   管理后台 · 反代渠道（admin/relay.html）- 渠道表渲染
   ① 已配置的反代渠道表（源 + 每个账号各自积分/签到 + 启停/编辑/测试/删除）
   （协议自检表在 admin-relay-probe-render*.js）
   只负责 HTML 片段；数据与交互见 admin-relay.js。
   积分/签到读后端缓存（relay_account_state），列表页不直接打上游；
   账号明细（每账号一行：积分 + 签到计划 + 一键签到）在
   admin-relay-accounts-render-20261111.js。
   ============================================================ */
'use strict';

const RelayRender = (() => {
  const T = App.esc;
  const num = v => (v === null || v === undefined || v === '') ? '—'
    : String(Math.round(Number(v) * 100) / 100);

  /**
   * ① 反代渠道单行：账号列 = 每个账号 + 它自己的剩余积分（展开前也能看）
   *
   * 展开入口（2026-11-26 用户反馈「为什么要点模型数才能看账号明细」）：
   * 原来只有「模型数」那格是按钮，而账号/积分明明就在旁边却点不动——
   * 管理员的直觉是「点账号看账号明细」。现在账号列、积分列、模型数列
   * 三格都可点（都带 data-ex），整格命中，不必瞄准小按钮。
   */
  function sourceRow(it) {
    const on = !!it.enabled;
    // 整格可点：cursor + title 提示，避免看起来像静态文本
    const exCell = (inner, title) =>
      '<td data-ex="1" style="cursor:pointer;" title="' + T(title) + '">' + inner + '</td>';
    return '<tr>' +
      '<td><b>' + T(it.name) + '</b><div class="muted">优先级 ' + T(it.priority) + '</div></td>' +
      '<td><span class="badge sm mid">' + T(it.protocol_name) + '</span>' +
      '<div class="muted">' + T(it.protocol) + '</div></td>' +
      exCell(RelayAccRender.accountCell(it), '点击展开/收起账号与模型明细') +
      exCell(RelayAccRender.creditCell(it), '点击展开/收起账号与模型明细') +
      '<td class="cell-fold mono" title="点击展开/收起完整URL">' + T(it.base_url) + '</td>' +
      '<td><span class="badge ' + (it.key_count ? 'on' : 'off') + '">' + T(it.key_count) + ' 个密钥</span></td>' +
      exCell('<span class="badge off sm">' + T(it.model_count || 0) + '</span>',
        '点击展开/收起账号与模型明细') +
      '<td><span class="badge ' + (on ? 'on' : 'off') + ' relay-status" data-id="' + T(it.id) +
      '" style="cursor:pointer;" title="点击切换启用/停用">' + (on ? '启用' : '停用') + '</span></td>' +
      '<td><div class="row-actions">' +
      '<button type="button" class="btn sm ghost" data-act="edit" data-id="' + T(it.id) + '">编辑</button>' +
      '<button type="button" class="btn sm ghost" data-act="test" data-id="' + T(it.id) + '">测试</button>' +
      '<button type="button" class="btn sm ghost" data-act="health" data-id="' + T(it.id) + '" title="只读检查冷却原因与剩余时间">检查</button>' +
      (it.protocol === 'workbuddy'
        ? '<button type="button" class="btn sm ghost" data-act="refresh-all" data-id="' + T(it.id) + '" title="用 refreshToken 为所有账号续期">一键续期</button>'
        : '') +
      '<button type="button" class="btn sm danger" data-act="delete" data-id="' + T(it.id) + '">删除</button>' +
      '</div></td></tr>' + detailRow(it);
  }

  /** ① 明细行（默认折叠）：顶部一键签到 + 每个账号一块（积分/签到）+ 模型块 */
  function detailRow(it) {
    // data-models 挂上该渠道已勾选的模型：账号块的「测试」按钮从这里随机挑一个
    //（勾选结果就是 source.models，未勾选的模型不会存进该字段）
    const mrows = Array.isArray(it.model_rows) ? it.model_rows : [];
    const picked = mrows.filter(m => m && m.id).map(m => ({ id: m.id }));
    return '<tr data-detail="1" data-models="' + T(JSON.stringify(picked)) + '"'
      + ' style="display:none;"><td colspan="9" style="padding:8px 14px;">'
      + RelayAccRender.detailBody(it) + '</td></tr>';
  }

  /** 顶部概览：渠道/账号/签到/合计积分（一眼看到规模与余额） */
  function summary(items) {
    const total = items.length;
    const enabled = items.filter(i => i.enabled).length;
    const accounts = items.reduce((n, i) => n + (Array.isArray(i.accounts) ? i.accounts.length : (i.key_count || 0)), 0);
    const checkin = items.reduce((n, i) => n + (Array.isArray(i.accounts)
      ? i.accounts.filter(a => a.checkin && a.checkin.enabled).length : 0), 0);
    const credits = items.reduce((sum, i) => sum + (Number(i.credits_sum) || 0), 0);
    const exhausted = items.reduce((n, i) => n + (Number(i.accounts_exhausted) || 0), 0);
    const chip = (label, value, cls) => '<span class="badge ' + cls + '" style="font-weight:600;padding:5px 10px;">' +
      T(label) + ' ' + T(value) + '</span>';
    return '<div style="display:flex;gap:8px;flex-wrap:wrap;">' +
      chip('渠道', enabled + ' / ' + total, 'mid') +
      chip('账号', accounts, 'off') +
      chip('自动签到', checkin, checkin ? 'on' : 'off') +
      chip('合计剩余积分', num(credits), 'ok') +
      (exhausted ? chip('积分已用完', exhausted, 'err') : '') + '</div>';
  }

  function sourcesCard(items) {
    items = items || [];
    const body = items.length ? items.map(sourceRow).join('')
      : '<tr><td colspan="9" class="empty">还没有反代渠道，点右上角「＋ 新增反代渠道」添加</td></tr>';
    return '<div class="card">' +
      '<div style="display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap;margin-bottom:10px;">' +
      '<h3 style="margin:0;font-size:14.5px;">已配置的反代渠道</h3>' + summary(items) + '</div>' +
      '<table><tr><th>名称</th><th>协议</th><th>账号（备注名）/ 各自积分</th><th>合计 / 可用性</th><th>上游URL</th><th>密钥数</th>' +
      '<th>模型数</th><th>状态</th><th>操作</th></tr><tbody>' + body + '</tbody></table>' +
      '<p class="hint" style="margin:10px 0 0;">积分显示最近一次缓存值（后台每 30 分钟刷新一轮），展开渠道可「刷新积分 / 一键签到全部账号」；' +
      '积分已用完的账号不会被请求，签到或充值拿到积分后自动恢复。</p></div>';
  }

  return { sourcesCard };
})();