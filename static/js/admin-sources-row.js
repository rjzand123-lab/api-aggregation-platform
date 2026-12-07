/* ============================================================
   管理后台 · API源 · 单行渲染（admin-sources-row.js）

   从 admin-sources.js 拆出（2026-12-04）：原文件加完等级 TAB 与排序后
   230 行，超 200 目标线。查重无重复，按**职责**拆：
     · 本文件：一行源长什么样（纯函数，无状态、无请求）
     · admin-sources.js：什么时候加载、点了之后调哪个接口

   ## 2026-12-07：反代渠道并入本表

   需求原话：「把反代的那几条渠道合并进 API源列表，反代渠道那一个页面
   就可以移除掉了」。所以这里不再按 is_relay 过滤掉反代源，而是在同一张表里
   用「协议」列区分：普通源显示 openai/anthropic，反代源显示协议展示名。

   反代特有的账号/积分明细不占主表列（主表列多了以后普通源会整片留白），
   改为折叠明细行（见 admin-sources-detail.js），点「账号」格展开。

   依赖：common.js（App.esc / App.arr / App.jsonObj / App.effortOpts）、
         admin-common.js（tierBadge）。须在 admin-sources.js 之前加载。
   ============================================================ */
'use strict';

window.AdminSourcesRow = (() => {
  const T = App.esc;
  const { tierBadge } = AdminCommon;

  /** 单行：普通源与反代源共用同一套列，差异只在「协议」格与是否可展开明细 */
  function rowHtml(s) {
    let models = [];
    try { models = JSON.parse(s.models || '[]'); } catch (e) {}
    const keyN = (s.keys || []).filter(k => k.enabled).length;
    const visN = App.arr(s.vision_models).length;
    // 模块 F：别名表 {源内模型名: 对外别名}，用于在模型列标注「真名 → 别名」
    const aliases = App.jsonObj(s.model_aliases);
    // 模型后缀显示思考档位（来自 model_meta.effort_json），如 DeepSeek-V4-Flash[high/extra_high]
    const meta = (s && typeof s.model_meta === 'object') ? s.model_meta : {};
    const modelStr = models.map(id => {
      const eff = App.effortOpts(meta[id] && meta[id].effort_json);
      const base = eff.length ? id + '[' + eff.join('/') + ']' : id;
      const al = aliases[id];
      return al ? base + ' ⇄ ' + al : base;
    }).join(', ') + (visN ? ' 🖼' + visN : '');

    // 协议格：反代源显示协议展示名 + 徽标；普通源保留 Anthropic 标记
    const isRelay = !!s.is_relay;
    const proto = isRelay
      ? '<span class="badge sm mid">' + T(s.relay_name || s.protocol) + '</span>'
      : (s.protocol === 'anthropic' ? ' <span class="badge sm mid">Anthropic</span>' : '');

    // 密钥格：反代源额外显示账号数（管理员看反代源时先关心「几个号」）
    const accN = isRelay && Array.isArray(s.accounts) ? s.accounts.length : 0;
    const keyCell = '<span class="badge on">' + keyN + ' 个密钥</span>'
      + (accN ? '<div class="muted" style="margin-top:2px;">' + accN + ' 个账号</div>' : '');

    // 明细入口：只有反代源有账号/积分块可展开
    const modelCell = isRelay
      ? '<td class="cell-fold mono" data-ex="1" style="cursor:pointer;" title="点击展开/收起账号与模型明细">'
        + T(modelStr) + '</td>'
      : '<td class="cell-fold mono" title="点击展开/收起完整模型列表">' + T(modelStr) + '</td>';

    return `
      <tr>
        <td>${+s.priority}</td>
        <td><b>${T(s.name)}</b>${proto}</td>
        <td>${tierBadge(+s.tier)}</td>
        <td class="cell-fold mono" title="点击展开/收起完整URL">${T(s.base_url)}</td>
        <td>${keyCell}</td>
        ${modelCell}
        <td>总${+s.request_count} · 成${+s.success_count} · 败${+s.fail_count}</td>
        <td><span class="badge ${+s.status ? 'on' : 'off'} src-status" data-id="${s.id}" style="cursor:pointer;" title="点击切换启用/停用">${+s.status ? '启用' : '停用'}</span></td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="edit" data-id="${s.id}">编辑</button>
          <button class="btn sm ghost" data-act="clone" data-id="${s.id}" title="复制为「(副本)」并停用，用于同平台多 Key 主备">克隆</button>
          <button class="btn sm ghost" data-act="test" data-id="${s.id}">测试</button>
          <button class="btn sm ghost" data-act="health" data-id="${s.id}" title="只读检查冷却原因与剩余时间">检查</button>
          ${(s.balance_url || '').trim() ? '<button class="btn sm ghost" data-act="balance" data-id="' + s.id + '">查余额</button>' : '<span class="btn sm ghost" style="opacity:.3;">—</span>'}
          <button class="btn sm danger" data-act="delete" data-id="${s.id}">删除</button>
        </div></td>
      </tr>` + detailRow(s);
  }

  /**
   * 反代源的折叠明细行（默认隐藏）
   *
   * 内容由 AdminSourcesDetail 提供（账号积分/签到 + 模型块），
   * 普通源返回空串——没有第二张表就不该多渲染一个空 tr，
   * 否则表格会出现看不见的空行（colspan 撑高）。
   */
  function detailRow(s) {
    if (!s.is_relay || typeof AdminSourcesDetail === 'undefined') return '';
    const body = AdminSourcesDetail.body(s);
    if (!body) return '';
    // data-models 挂该源已勾选的模型：账号块的「测试」按钮从这里随机挑一个
    const mrows = Array.isArray(s.model_rows) ? s.model_rows : [];
    const picked = mrows.filter(m => m && m.id).map(m => ({ id: m.id }));
    return '<tr data-detail="1" data-models="' + T(JSON.stringify(picked)) + '"'
      + ' style="display:none;"><td colspan="9" style="padding:8px 14px;">'
      + body + '</td></tr>';
  }

  return { rowHtml: rowHtml };
})();
