/* 管理端·调度与会话 /「调度配置」区块：读取 dispatch_settings、渲染表单并保存。 */
'use strict';

window.DispatchConfig = (() => {
  const R = window.DispatchRender;
  const T = App.esc;
  const STRATEGY = [
    ['weighted', 'weighted（加权随机）'], ['round_robin', 'round_robin（轮询）'],
    ['least_concurrency', 'least_concurrency（最小并发）'], ['lowest_latency', 'lowest_latency（最低延迟）'],
    ['success_rate', 'success_rate（成功率优先）'], ['cost', 'cost（成本最低）'],
  ];
  const ENGINE = [['legacy', 'legacy（旧选源）'], ['enabled', 'enabled（新调度引擎）']];
  const WEIGHT = [
    ['channel_then_account', 'channel_then_account（渠道优先，再账号）'],
    ['channel', 'channel（只看渠道权重）'], ['account', 'account（只看账号权重）'],
  ];
  const FIELDS = [
    { k: 'dispatch_engine', label: '调度引擎', type: 'select', opts: ENGINE, desc: 'legacy 走旧选源，enabled 走新调度引擎（阶段 4）' },
    { k: 'dispatch_strategy', label: '默认调度策略', type: 'select', opts: STRATEGY, desc: '候选渠道/账号的排序策略' },
    { k: 'dispatch_weight_source', label: '权重来源', type: 'select', opts: WEIGHT, desc: '加权时同时看渠道和账号，还是只看其中一方' },
    { k: 'dispatch_audit_sample', label: '审计采样百分比', type: 'int', min: 0, max: 100, desc: '0-100；只对成功请求按比例记录，失败请求恒记' },
    { k: 'dispatch_circuit_enabled', label: '熔断器总开关', type: 'bool', desc: '关闭后不再因失败率熔断任何目标' },
    { k: 'cb_fail_rate', label: '熔断失败率阈值', type: 'float', min: 0, max: 1, step: 0.01, desc: '窗口内失败率超过该值就熔断（0~1 小数，如 0.5=50%）' },
    { k: 'cb_min_requests', label: '熔断最小样本数', type: 'int', min: 1, max: 10000, desc: '窗口内请求数不足该值时不会熔断，避免小样本误判' },
    { k: 'cb_open_seconds', label: '熔断打开时长（秒）', type: 'int', min: 1, max: 3600, desc: '首次熔断后保持打开的秒数' },
    { k: 'cb_open_max_seconds', label: '指数退避封顶（秒）', type: 'int', min: 1, max: 86400, desc: '连续熔断时打开时长指数增长，最多不超过这个秒数' },
    { k: 'cb_half_open_probes', label: '半开放行探测数', type: 'int', min: 1, max: 100, desc: '熔断到期转半开时，允许放行几个试探请求' },
    { k: 'dispatch_lease_token', label: '密钥租约 token 校验', type: 'bool', desc: '阶段 4 强制开启，仅保留键位兼容' },
    { k: 'dispatch_health_check_enabled', label: '主动健康检查', type: 'bool', desc: '是否定期主动探测渠道/账号可用性' },
    { k: 'dispatch_health_interval', label: '健康检查间隔（秒）', type: 'int', min: 5, max: 86400, desc: '两次主动探测之间的秒数' },
    { k: 'dispatch_health_fail_threshold', label: '健康检查失败阈值', type: 'int', min: 1, max: 100, desc: '连续探测失败达到该次数会触发熔断' },
  ];
  let host = null;

  function statCard(num, label, note) {
    return '<div class="mo-stat"><div class="mo-stat-num">' + T(num) + '</div>'
      + '<div class="mo-stat-lbl">' + T(label) + '</div>'
      + (note ? '<div class="mo-stat-note">' + T(note) + '</div>' : '') + '</div>';
  }

  function fieldHtml(f, cur, def) {
    const id = 'dc-' + f.k;
    const v = cur === undefined || cur === null ? '' : String(cur);
    let input;
    if (f.type === 'select') {
      input = '<select id="' + id + '">' + f.opts.map(o =>
        '<option value="' + T(o[0]) + '"' + (o[0] === v ? ' selected' : '') + '>' + T(o[1]) + '</option>').join('') + '</select>';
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
    return '<div class="mo-f" style="flex:1 1 240px;"><label for="' + id + '">' + T(f.label) + '</label>'
      + input + '<div class="hint" style="margin:4px 0 0;">' + T(tip) + '</div></div>';
  }

  function render(d) {
    const s = d.settings || {};
    const defs = d.defaults || {};
    const cb = d.cb || {};
    const summary = '<div class="mo-stats">'
      + statCard(R.txt('engine_mode', d.engine_mode), '调度引擎')
      + statCard(R.txt('circuit_enabled', d.circuit_enabled), '熔断总开关')
      + statCard(d.audit_sample === undefined || d.audit_sample === null ? '—' : d.audit_sample + '%', '审计采样百分比')
      + statCard(R.txt('health_check_enabled', d.health_check_enabled), '主动健康检查')
      + statCard(cb.FailRate !== undefined ? Math.round(cb.FailRate * 100) + '%' : '—', '熔断失败率阈值', '当前生效值')
      + statCard(cb.OpenSeconds !== undefined ? cb.OpenSeconds + ' 秒' : '—', '熔断打开时长', '当前生效值')
      + '</div>';
    host.innerHTML = '<div class="card">'
      + '<div class="mo-h3">当前生效状态</div>'
      + '<p class="mo-desc">下面是系统按已保存配置生效后的结果（只读）：</p>' + summary
      + '<div class="mo-sec"><div class="mo-h3">策略配置</div>'
      + '<p class="mo-desc">修改后点「保存调度配置」一次性提交，后端逐项校验，任一项非法则整体不保存。</p>'
      + '<div style="display:flex;gap:12px;flex-wrap:wrap;">'
      + FIELDS.map(f => fieldHtml(f, s[f.k], defs[f.k])).join('') + '</div>'
      + '<div style="display:flex;gap:8px;margin-top:16px;">'
      + '<button class="btn primary" type="button" id="dc-save">保存调度配置</button>'
      + '<button class="btn ghost" type="button" id="dc-reload">重新加载</button></div></div></div>';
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
