/* ============================================================
   管理后台 · 费率规则（admin/prices.html）
   匹配优先级：源+精确模型 > 源+* > 全站+精确模型 > 全站+*；无匹配=不扣费
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;
  // 单价展示：口径为「元/每百万 token」，数值量级 0~60 常见，极小值（如 0.02）也要看清
  const price = n => {
    const v = +n || 0;
    if (v === 0) return '0';
    if (v < 0.01) return v.toFixed(4);   // 0.0002 这类极小价保留有效小数
    if (v < 1) return v.toFixed(3);
    if (v < 100) return v.toFixed(2).replace(/\.?0+$/, '');
    return v.toFixed(2);
  };
  let sources = [];

  try {
    const d = await Api.call('/api/admin.php?route=sources');
    sources = (d.sources || []).map(s => ({ id: +s.id, name: s.name }));
  } catch (e) { /* 源列表拿不到时弹窗里只剩「全站」，不阻塞页面 */ }

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=price_list'); } catch (e) { return apiErr(e); }
    const rules = d.rules || [];
    view.innerHTML = `
      <div class="view-head">
        <h2>费率规则</h2>
        <button class="btn primary" id="rule-add">＋ 新增费率</button>
      </div>
      <div class="card">
        <h3 style="margin:0 0 8px;">欠费拦截</h3>
        <p class="hint" style="margin:0 0 10px;">关闭时只记账不拦截（升级后默认，避免存量密钥因余额为 0 被拒）；开启后余额不足返回 402，密钥触顶返回 403。</p>
        <button class="btn ${d.enforce ? 'danger' : 'ghost'}" id="enforce-btn">${d.enforce ? '● 拦截已开启，点击关闭' : '○ 拦截已关闭，点击开启'}</button>
      </div>
      <div class="card">
        <table>
          <tr><th>适用范围</th><th>模型</th><th>输入(元/百万)</th><th>输出(元/百万)</th><th>缓存命中(元/百万)</th><th>空闲时段(元/百万)</th><th>状态</th><th>备注</th><th>操作</th></tr>
          <tbody id="rule-rows"></tbody>
        </table>
        ${rules.length ? '' : '<p class="empty">还没有费率规则，所有调用都不计费</p>'}
      </div>`;
    document.getElementById('rule-add').addEventListener('click', () => openRule());
    document.getElementById('enforce-btn').addEventListener('click', () => {
      Api.call('/api/admin.php?route=billing_switch', { method: 'POST', body: { enforce: d.enforce ? 0 : 1 }, csrf: true })
        .then(() => { App.flash(d.enforce ? '已关闭欠费拦截' : '已开启欠费拦截'); load(); }).catch(apiErr);
    });
    const tbody = document.getElementById('rule-rows');
    tbody.innerHTML = rules.map(r => `
      <tr>
        <td><b>${r.source_id === null ? '全站默认' : T(r.source_name || ('源#' + r.source_id))}</b></td>
        <td>${T(r.model)}</td>
        <td>${price(r.input_price)}</td>
        <td>${price(r.output_price)}</td>
        <td>${price(r.cached_price)}</td>
        <td>${r.input_price_offpeak === null || r.input_price_offpeak === undefined
          ? '<span class="muted" title="该规则不分峰谷，全天同价">不分峰谷</span>'
          : '<span class="mono">' + price(r.input_price_offpeak) + ' / ' + price(r.output_price_offpeak) + ' / ' + price(r.cached_price_offpeak) + '</span>'}</td>
        <td>${r.enabled ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td class="muted">${T(r.remark || '')}</td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="edit" data-id="${r.id}">编辑</button>
          <button class="btn sm danger" data-act="del" data-id="${r.id}">删除</button>
        </div></td>
      </tr>`).join('');
    tbody.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const id = +btn.dataset.id;
      const rule = rules.find(r => +r.id === id);
      if (btn.dataset.act === 'edit') return openRule(rule);
      App.confirmDialog('确定删除这条费率规则？已产生的流水不受影响。', () => {
        Api.call('/api/admin.php?route=price_delete', { method: 'POST', body: { id }, csrf: true })
          .then(() => { App.flash('已删除'); load(); }).catch(apiErr);
      });
    }));
  }

  function openRule(rule) {
    const isEdit = !!rule;
    const v = s => (s === undefined || s === null) ? '' : s;
    const opts = [{ id: 0, name: '全站默认' }].concat(sources).map(s =>
      `<option value="${s.id}" ${+v(rule && rule.source_id) === s.id ? 'selected' : ''}>${T(s.name)}</option>`).join('');
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑费率' : '新增费率'}</h3>
        <p class="modal-sub">单价单位：元 / 每百万 token（与厂商官方报价同一口径，如 DeepSeek 输入 2 元/百万就填 2）。输入单价只作用于「未命中缓存」的输入部分。<br>空闲时段单价留空 = 该规则不分峰谷（全天同价）；填了就按 DeepSeek 官方峰谷口径生效：北京时间周一至周五 9:00-12:00 / 14:00-18:00 为高峰，其余为空闲。</p>
        <form id="rule-form">
          <label>适用源</label>
          <select name="source_id">${opts}</select>
          <label>模型（留空或 * 表示该范围内所有模型）</label>
          <input type="text" name="model" value="${App.esc(v(rule && rule.model))}" placeholder="deepseek-chat 或 *">
          <label>输入单价</label>
          <input type="number" name="input_price" step="0.01" min="0" value="${v(rule ? rule.input_price : 0)}">
          <label>输出单价</label>
          <input type="number" name="output_price" step="0.01" min="0" value="${v(rule ? rule.output_price : 0)}">
          <label>缓存命中单价</label>
          <input type="number" name="cached_price" step="0.01" min="0" value="${v(rule ? rule.cached_price : 0)}">
          <label>空闲时段：输入 / 输出 / 缓存命中（留空=不分峰谷）</label>
          <div class="row">
            <input type="number" name="input_price_offpeak" step="0.01" min="0" placeholder="留空"
              value="${rule && rule.input_price_offpeak !== null && rule.input_price_offpeak !== undefined ? v(rule.input_price_offpeak) : ''}">
            <input type="number" name="output_price_offpeak" step="0.01" min="0" placeholder="留空"
              value="${rule && rule.output_price_offpeak !== null && rule.output_price_offpeak !== undefined ? v(rule.output_price_offpeak) : ''}">
            <input type="number" name="cached_price_offpeak" step="0.01" min="0" placeholder="留空"
              value="${rule && rule.cached_price_offpeak !== null && rule.cached_price_offpeak !== undefined ? v(rule.cached_price_offpeak) : ''}">
          </div>
          <label>备注</label>
          <input type="text" name="remark" value="${App.esc(v(rule && rule.remark))}" placeholder="如 DeepSeek 官方价 1/2 元">
          <label style="margin-top:10px;"><input type="checkbox" name="enabled" ${!isEdit || rule.enabled ? 'checked' : ''}>启用</label>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>`);
    document.getElementById('rule-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      const body = {
        id: isEdit ? rule.id : 0,
        source_id: +f.source_id.value,
        model: f.model.value.trim(),
        input_price: +f.input_price.value,
        output_price: +f.output_price.value,
        cached_price: +f.cached_price.value,
        // 谷时价：留空传空串，后端识别为空 -> NULL（不分峰谷）
        input_price_offpeak: f.input_price_offpeak.value === '' ? '' : +f.input_price_offpeak.value,
        output_price_offpeak: f.output_price_offpeak.value === '' ? '' : +f.output_price_offpeak.value,
        cached_price_offpeak: f.cached_price_offpeak.value === '' ? '' : +f.cached_price_offpeak.value,
        enabled: f.enabled.checked ? 1 : 0,
        remark: f.remark.value.trim(),
      };
      try {
        await Api.request('/api/admin.php?route=price_save', { method: 'POST', body, csrf: true });
        close(); App.flash('已保存'); load();
      } catch (e) { apiErr(e); }
    });
  }

  await load();
})();
