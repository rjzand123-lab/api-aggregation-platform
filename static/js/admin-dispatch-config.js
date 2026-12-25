/* 管理端·调度与会话 /「调度配置」区块：读取 dispatch_settings、渲染表单并保存。 */
'use strict';

window.DispatchConfig = (() => {
  const R = window.DispatchRender;
  const T = App.esc;
  const FIELDS = [
    { k: 'dispatch_engine', label: '调度引擎', type: 'select', opts: ['legacy', 'enabled'], desc: 'legacy 走旧选源，enabled 走新调度引擎' },
    { k: 'dispatch_strategy', label: '默认调度策略', type: 'select', opts: ['weighted', 'round_robin', 'least_concurrency', 'lowest_latency', 'success_rate', 'cost'], desc: '调度排序策略' },
    { k: 'dispatch_weight_source', label: '权重来源', type: 'select', opts: ['channel_then_account', 'channel', 'account'], desc: '调度权重来源' },
    { k: 'dispatch_audit_sample', label: '审计采样百分比', type: 'int', min: 0, max: 100, desc: '0-100；失败请求恒记' },
    { k: 'dispatch_circuit_enabled', label: '熔断器总开关', type: 'bool', desc: '调度熔断器总开关' },
    { k: 'cb_fail_rate', label: '熔断失败率阈值', type: 'float', min: 0, max: 1, step: 0.01, desc: '熔断失败率阈值（0~1 小数）' },
    { k: 'cb_min_requests', label: '熔断最小样本数', type: 'int', min: 1, max: 10000, desc: '熔断窗口最小样本数' },
    { k: 'cb_open_seconds', label: '熔断打开时长（秒）', type: 'int', min: 1, max: 3600, desc: '指数退避基数秒' },
    { k: 'cb_open_max_seconds', label: '指数退避封顶（秒）', type: 'int', min: 1, max: 86400, desc: '指数退避时长封顶秒数' },
    { k: 'cb_half_open_probes', label: '半开放行探测数', type: 'int', min: 1, max: 100, desc: '半开状态放行探测数' },
    { k: 'dispatch_lease_token', label: '密钥租约 token 校验', type: 'bool', desc: '阶段 4 强制开，保留键兼容' },
    { k: 'dispatch_health_check_enabled', label: '主动健康检查', type: 'bool', desc: '主动健康检查总开关' },
    { k: 'dispatch_health_interval', label: '健康检查间隔（秒）', type: 'int', min: 5, max: 86400, desc: '主动健康检查间隔秒数' },
    { k: 'dispatch_health_fail_threshold', label: '健康检查失败阈值', type: 'int', min: 1, max: 100, desc: '连续失败触发熔断阈值' },
  ];
  let host = null;

  function fieldHtml(f, cur, def) {
    const id = 'dc-' + f.k;
    const v = cur === undefined || cur === null ? '' : String(cur);
    let input;
    if (f.type === 'select') {
      input = '<select id="' + id + '">' + f.opts.map(o =>
        '<option value="' + T(o) + '"' + (o === v ? ' selected' : '') + '>' + T(o) + '</option>').join('') + '</select>';
    } else if (f.type === 'bool') {
      const on = v === '1' || v === 'true' || v === 'on' || v === 'yes';
      input = '<select id="' + id + '"><option value="1"' + (on ? ' selected' : '') + '>开启</option>'
        + '<option value="0"' + (!on ? ' selected' : '') + '>关闭</option></select>';
    } else {
      const step = f.type === 'float' ? (f.step || 0.01) : 1;
      input = '<input type="number" id="' + id + '" min="' + f.min + '" max="' + f.max
        + '" step="' + step + '" value="' + T(v) + '">';
    }
    const tip = (f.desc || '') + (def !== undefined && def !== '' ? '（默认 ' + def + '）' : '');
    return '<div style="min-width:220px;flex:1 1 220px;"><label for="' + id + '">' + T(f.label) + '</label>'
      + input + '<div class="hint" style="margin:4px 0 0;">' + T(tip) + '</div></div>';
  }

  function render(d) {
    const s = d.settings || {};
    const defs = d.defaults || {};
    const summary = R.kv({
      engine_mode: d.engine_mode,
      circuit_enabled: d.circuit_enabled,
      cb: d.cb,
      audit_sample: d.audit_sample,
      health_check_enabled: d.health_check_enabled,
      health_interval: d.health_interval,
      health_fail_threshold: d.health_fail_threshold,
    });
    host.innerHTML = '<div class="card"><h3>当前生效状态</h3>' + summary
      + '<h3 style="margin-top:16px;">策略配置</h3>'
      + '<div style="display:flex;gap:12px;flex-wrap:wrap;">'
      + FIELDS.map(f => fieldHtml(f, s[f.k], defs[f.k])).join('') + '</div>'
      + '<div style="display:flex;gap:8px;margin-top:12px;">'
      + '<button class="btn primary" type="button" id="dc-save">保存调度配置</button>'
      + '<button class="btn ghost" type="button" id="dc-reload">重新加载</button></div></div>';
    document.getElementById('dc-save').addEventListener('click', save);
    document.getElementById('dc-reload').addEventListener('click', load);
  }

  function collect() {
    const body = {};
    for (const f of FIELDS) {
      const el = document.getElementById('dc-' + f.k);
      if (!el) continue;
      const raw = String(el.value).trim();
      if (f.type === 'int' || f.type === 'float') {
        if (raw === '') throw new Error('请填写 ' + f.label);
        const n = Number(raw);
        if (!isFinite(n)) throw new Error(f.label + ' 必须是数字');
        if (n < f.min || n > f.max) throw new Error(f.label + ' 需在 ' + f.min + '~' + f.max + ' 之间');
        body[f.k] = n;
      } else {
        body[f.k] = raw;
      }
    }
    return body;
  }

  async function save() {
    let body;
    try { body = collect(); } catch (e) { App.flash(e.message, true); return; }
    const btn = document.getElementById('dc-save');
    if (btn) btn.disabled = true;
    try {
      const res = await Api.call('/api/admin?route=dispatch_set', { method: 'POST', csrf: true, body: body });
      const n = (res && res.count) || Object.keys(body).length;
      App.flash('已保存 ' + n + ' 项调度配置');
      await load();
    } catch (e) {
      AdminCommon.apiErr(e);
      if (btn) btn.disabled = false;
    }
  }

  async function load() {
    if (!host) return;
    host.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin?route=dispatch_settings', {}, true); }
    catch (e) {
      host.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>';
      AdminCommon.apiErr(e);
      return;
    }
    render(d || {});
  }

  function mount(el) { host = el; load(); }

  return { mount, load };
})();
