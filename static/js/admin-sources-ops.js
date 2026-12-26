/* 管理后台 · API源 /「健康与熔断」区域（admin-sources-ops.js）
   职责：在 API 源页挂载健康状态、熔断状态、主动健康检查配置，以及「上游账号随机分配」配置卡片。
   说明：健康/熔断渲染复用 DispatchCircuit；配置读写复用现有 dispatch_settings / dispatch_set 接口。
   依赖：AdminTabs、DispatchRender、DispatchCircuit、Api、AdminCommon */
'use strict';

window.AdminSourcesOps = (() => {
  const T = App.esc;
  const TIER_LABEL = { '0': '初级', '1': '中级', '2': '高级', '3': '最高' };
  const HEALTH_FIELDS = [
    { k: 'dispatch_health_check_enabled', label: '主动健康检查', type: 'bool', desc: '是否定期主动探测渠道/账号可用性' },
    { k: 'dispatch_health_interval', label: '健康检查间隔（秒）', type: 'int', min: 5, max: 86400, desc: '两次主动探测之间的秒数' },
    { k: 'dispatch_health_fail_threshold', label: '健康检查失败阈值', type: 'int', min: 1, max: 100, desc: '连续探测失败达到该次数会触发熔断' },
  ];

  let settings = {};
  let sources = [];
  let mounted = false;
  let optSig = '';

  function cfgField(f, cur, def) {
    const id = 'ops-' + f.k;
    const v = cur === undefined || cur === null ? '' : String(cur);
    let input;
    if (f.type === 'bool') {
      const on = v === '1' || v === 'true' || v === 'on' || v === 'yes';
      input = '<select id="' + id + '"><option value="1"' + (on ? ' selected' : '') + '>开启</option>'
        + '<option value="0"' + (!on ? ' selected' : '') + '>关闭</option></select>';
    } else {
      input = '<input type="number" id="' + id + '" min="' + f.min + '" max="' + f.max
        + '" step="1" value="' + T(v) + '">';
    }
    const tip = (f.desc || '') + (def !== undefined && def !== '' ? '（默认 ' + def + '）' : '');
    return '<div class="mo-f" style="flex:1 1 240px;"><label for="' + id + '">' + T(f.label) + '</label>'
      + input + '<div class="hint" style="margin:4px 0 0;">' + T(tip) + '</div></div>';
  }

  function renderHealthCfg(d) {
    const host = document.getElementById('ops-healthcfg-host');
    if (!host) return;
    const s = d.settings || {};
    const defs = d.defaults || {};
    host.innerHTML = '<div class="card">'
      + '<div class="mo-h3">主动健康检查</div>'
      + '<p class="mo-desc">定期主动探测渠道/账号可用性；连续失败达到阈值会触发熔断。'
      + '修改后点「保存健康检查配置」，后端逐项校验，任一项非法则整体不保存。</p>'
      + '<div style="display:flex;gap:12px;flex-wrap:wrap;">'
      + HEALTH_FIELDS.map(f => cfgField(f, s[f.k], defs[f.k])).join('') + '</div>'
      + '<div style="display:flex;gap:8px;margin-top:16px;align-items:center;">'
      + '<button class="btn primary" type="button" id="ops-healthcfg-save">保存健康检查配置</button>'
      + '<span class="hint" id="ops-healthcfg-msg"></span></div></div>';
    const btn = document.getElementById('ops-healthcfg-save');
    if (btn) btn.addEventListener('click', saveHealthCfg);
  }

  function collectHealthCfg() {
    const body = {};
    for (const f of HEALTH_FIELDS) {
      const el = document.getElementById('ops-' + f.k);
      if (!el) continue;
      const raw = String(el.value).trim();
      if (f.type === 'int') {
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

  async function saveHealthCfg() {
    const msg = document.getElementById('ops-healthcfg-msg');
    let body;
    try { body = collectHealthCfg(); } catch (e) {
      if (msg) msg.textContent = e.message;
      App.flash(e.message, true);
      return;
    }
    const btn = document.getElementById('ops-healthcfg-save');
    if (btn) btn.disabled = true;
    try {
      const res = await Api.call('/api/admin?route=dispatch_set', { method: 'POST', csrf: true, body: body });
      App.flash('已保存 ' + ((res && res.count) || Object.keys(body).length) + ' 项健康检查配置');
      await loadSettings();
    } catch (e) {
      if (btn) btn.disabled = false;
      const base = (e && e.message) ? e.message : String(e || '未知错误');
      if (msg) msg.textContent = '保存失败：' + base;
      App.flash('保存健康检查配置失败：' + base, true);
    }
  }

  function parseScope(raw) {
    let obj = raw;
    if (typeof raw === 'string') {
      try { obj = JSON.parse(raw); } catch (e) { return { protocols: [], tiers: [] }; }
    }
    if (!obj || typeof obj !== 'object') return { protocols: [], tiers: [] };
    return {
      protocols: Array.isArray(obj.protocols) ? obj.protocols.map(String) : [],
      tiers: Array.isArray(obj.tiers) ? obj.tiers.map(String) : [],
    };
  }

  function protocolOptions() {
    const seen = new Map();
    sources.forEach(s => {
      const p = s && s.protocol ? String(s.protocol) : '';
      if (!p || seen.has(p)) return;
      const name = s.relay_name ? String(s.relay_name) : p;
      seen.set(p, name === p ? p : name + '（' + p + '）');
    });
    return Array.from(seen.entries()).map(([v, label]) => [v, label]);
  }

  function tierOptions() {
    const set = new Set();
    sources.forEach(s => {
      const t = +s.tier;
      if (!isFinite(t)) return;
      set.add(String(t === 4 ? 3 : t));
    });
    return Array.from(set).sort((a, b) => +a - +b)
      .map(v => [v, TIER_LABEL[v] || ('档位 ' + v)]);
  }

  function optSignature() {
    return JSON.stringify([protocolOptions(), tierOptions()]);
  }

  function currentChecked(name) {
    return Array.from(document.querySelectorAll('input[name="' + name + '"]:checked'))
      .map(el => el.value);
  }

  function renderRandom(d, scopeOverride) {
    const host = document.getElementById('ops-random-host');
    if (!host) return;
    const scope = scopeOverride || parseScope((d.settings || {}).random_assign_scope);
    const pOpts = protocolOptions();
    const tOpts = tierOptions();
    const pChecked = new Set(scope.protocols);
    const tChecked = new Set(scope.tiers);
    const chk = (name, val, label, checked) =>
      '<label style="display:inline-flex;align-items:center;gap:6px;margin:0 14px 8px 0;font-size:var(--fs-1, 11px);">'
      + '<input type="checkbox" name="' + name + '" value="' + T(val) + '"' + (checked ? ' checked' : '') + '>'
      + '<span>' + T(label) + '</span></label>';
    host.innerHTML = '<div class="card">'
      + '<div class="mo-h3">上游账号随机分配</div>'
      + '<p class="mo-desc">决定<b>上游账号选择是否随机分配</b>，用于避免同一会话 ID 长期绑定某个上游账号被限流；'
      + '与「平台生成会话 ID」不是一回事。全部不勾表示<b>不限（全部渠道/档位可用）</b>，保持现有行为。</p>'
      + '<div class="mo-sec"><div class="mo-h3">适用渠道 / 协议</div>'
      + (pOpts.length ? '<div>' + pOpts.map(([v, l]) => chk('ops-ra-proto', v, l, pChecked.has(v))).join('') + '</div>'
        : '<p class="hint">当前源列表里还没有可选的协议。</p>')
      + '</div>'
      + '<div class="mo-sec"><div class="mo-h3">适用档位</div>'
      + (tOpts.length ? '<div>' + tOpts.map(([v, l]) => chk('ops-ra-tier', v, l, tChecked.has(v))).join('') + '</div>'
        : '<p class="hint">当前源列表里还没有可选的档位。</p>')
      + '</div>'
      + '<div style="display:flex;gap:8px;margin-top:16px;align-items:center;">'
      + '<button class="btn primary" type="button" id="ops-ra-save">保存随机分配范围</button>'
      + '<span class="hint" id="ops-ra-msg"></span></div></div>';
    optSig = optSignature();
    const btn = document.getElementById('ops-ra-save');
    if (btn) btn.addEventListener('click', saveRandom);
  }

  async function saveRandom() {
    const msg = document.getElementById('ops-ra-msg');
    const protocols = currentChecked('ops-ra-proto');
    const tiers = currentChecked('ops-ra-tier');
    const btn = document.getElementById('ops-ra-save');
    if (btn) btn.disabled = true;
    if (msg) msg.textContent = '保存中…';
    try {
      const res = await Api.call('/api/admin?route=dispatch_set', {
        method: 'POST', csrf: true,
        body: { random_assign_scope: { protocols: protocols, tiers: tiers } },
      });
      App.flash('已保存随机分配范围' + (res && res.count ? '（' + res.count + ' 项）' : ''));
      await loadSettings();
    } catch (e) {
      if (btn) btn.disabled = false;
      const base = (e && e.message) ? e.message : String(e || '未知错误');
      if (msg) msg.textContent = '保存失败：' + base + '（后端可能尚未支持 random_assign_scope，或参数不合法）';
      App.flash('保存随机分配范围失败：' + base, true);
    }
  }

  async function loadSettings() {
    let d;
    try { d = await Api.call('/api/admin?route=dispatch_settings', {}, true); }
    catch (e) {
      const html = '<div class="card"><p class="hint">调度配置加载失败：'
        + T((e && e.message) ? e.message : String(e || '')) + '</p></div>';
      const h1 = document.getElementById('ops-healthcfg-host');
      const h2 = document.getElementById('ops-random-host');
      if (h1) h1.innerHTML = html;
      if (h2) h2.innerHTML = html;
      AdminCommon.apiErr(e);
      return;
    }
    settings = (d && d.settings) || {};
    renderHealthCfg(d || {});
    renderRandom(d || {});
  }

  function syncSources(list) {
    sources = Array.isArray(list) ? list : [];
    if (!mounted) return;
    const sig = optSignature();
    if (sig === optSig) return;
    const host = document.getElementById('ops-random-host');
    if (!host || !host.querySelector('#ops-ra-save')) return;
    const hasOpts = !!host.querySelector('input[name="ops-ra-proto"], input[name="ops-ra-tier"]');
    const scope = hasOpts
      ? { protocols: currentChecked('ops-ra-proto'), tiers: currentChecked('ops-ra-tier') }
      : parseScope(settings.random_assign_scope);
    renderRandom({ settings: settings }, scope);
  }

  function mount(host, getSources) {
    if (!host || mounted) return;
    if (!window.AdminTabs) {
      host.innerHTML = '<div class="card"><p class="hint">页内标签组件未加载，请强制刷新（Ctrl+Shift+R）后重试。</p></div>';
      return;
    }
    mounted = true;
    if (typeof getSources === 'function') {
      try { sources = getSources() || []; } catch (e) { sources = []; }
    }
    const tabs = AdminTabs.build([
      { id: 'health', label: '健康状态', html: '<div id="ops-health-host"><div class="loading">加载中…</div></div>' },
      { id: 'circuit', label: '熔断状态', html: '<div id="ops-circuit-host"><div class="loading">加载中…</div></div>' },
      { id: 'healthcfg', label: '主动健康检查', html: '<div id="ops-healthcfg-host"><div class="loading">加载中…</div></div>' },
      { id: 'random', label: '上游账号随机分配', html: '<div id="ops-random-host"><div class="loading">加载中…</div></div>' },
    ]);
    host.innerHTML = '<div class="mo-intro"><h3>健康与熔断</h3>'
      + '<p>原「系统设置 → 调度与会话」里的健康与熔断相关能力集中到这里，和 API 源放在一起：'
      + '查看健康状态与熔断记录、配置主动健康检查，以及设置上游账号随机分配的适用范围。</p></div>'
      + tabs.html;
    tabs.bind(host);
    if (window.DispatchCircuit) {
      window.DispatchCircuit.mountHealth(host.querySelector('#ops-health-host'));
      window.DispatchCircuit.mountCircuit(host.querySelector('#ops-circuit-host'));
    } else {
      const miss = '<div class="card"><p class="hint">健康/熔断组件未加载，请强制刷新后重试。</p></div>';
      const hh = host.querySelector('#ops-health-host');
      const ch = host.querySelector('#ops-circuit-host');
      if (hh) hh.innerHTML = miss;
      if (ch) ch.innerHTML = miss;
    }
    loadSettings();
  }

  return { mount, syncSources };
})();
