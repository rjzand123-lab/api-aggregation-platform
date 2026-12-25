/* 管理端·调度与会话：通用渲染辅助（表头中文化 / 值格式化 / 表格 / 键值 / 表单字段 / URL 拼装）。 */
'use strict';

window.DispatchRender = (() => {
  const T = App.esc;

  const LBL = {
    id: '编号', request_id: '请求 ID', client_key_id: '密钥 ID', public_model: '公共模型',
    strategy: '调度策略', candidates_json: '候选明细', excluded_json: '排除原因',
    chosen_channel_id: '命中渠道', chosen_account_id: '命中账号', chosen_upstream_model: '命中上游模型',
    capability_snapshot_id: '能力快照 ID', reason: '决策原因', session_id: '会话 ID', created_at: '时间',
    scope: '范围', target_id: '目标 ID', state: '熔断状态', fail_count: '失败次数',
    success_count: '成功次数', consecutive_fail: '连续失败', last_error_code: '最近错误码',
    half_open_probes: '半开探测数', backoff: '退避次数', manual_override: '人工恢复',
    updated_at: '更新时间', opened_at: '熔断开始', open_until: '熔断截止', remaining: '剩余秒数',
    engine_mode: '调度引擎', circuit_enabled: '熔断总开关', cb: '熔断参数', audit_sample: '审计采样百分比',
    health_check_enabled: '主动健康检查', health_interval: '健康检查间隔（秒）',
    health_fail_threshold: '健康检查失败阈值', user_id: '用户 ID', channel_id: '渠道 ID',
    provider_id: '供应商 ID', account_id: '账号 ID', account_key: '账号标识', upstream_model: '上游模型',
    last_used_at: '最近使用', expires_at: '过期时间', bind_generation: '绑定代数',
    invalidated_reason: '失效原因', is_active: '是否活跃', source_id: '来源 ID', model: '模型',
    status: '结果', status_code: 'HTTP 状态码', response_ms: '耗时（ms）', ttft_ms: '首字耗时（ms）',
    prompt_tokens: '输入 tokens', completion_tokens: '输出 tokens', cost: '费用',
    attempt_count: '尝试次数', dispatch_decision_id: '调度决策 ID', dispatch_strategy: '调度策略',
    requested_at: '请求时间', health: '健康状态', circuit: '熔断状态', ok: '是否成功',
    latency_ms: '延迟（ms）', check_type: '检查方式', error_message: '错误信息', checked_at: '检查时间',
    interval: '检查间隔（秒）', fail_threshold: '失败阈值', enabled: '是否启用',
  };
  const STATE = { closed: '正常（closed）', open: '熔断中（open）', half_open: '半开试探（half_open）' };
  const HEALTH = { ok: '正常', failed: '异常', unknown: '未知' };

  function label(key) { return LBL[key] || key; }

  function fmt(v) {
    if (v === null || v === undefined) return '—';
    if (typeof v === 'object') {
      try { return JSON.stringify(v); } catch (e) { return String(v); }
    }
    return String(v);
  }

  /** 按字段语义把原始值翻成中文；未收录字段原样返回 */
  function txt(key, v) {
    if (v === null || v === undefined || v === '') return '—';
    if (typeof v === 'boolean') v = v ? '1' : '0';
    const s = fmt(v);
    if (key === 'state') return STATE[s] || s;
    if (key === 'health') return HEALTH[s] || s;
    if (key === 'engine_mode') return s === 'enabled' ? '新调度引擎' : (s === 'legacy' ? '旧选源（legacy）' : s);
    if (key === 'is_active') return (s === '1' || s === 'true') ? '活跃' : '已释放';
    if (key === 'manual_override' || key === 'enabled' || key === 'ok') {
      if (s === '1' || s === 'true') return '是';
      if (s === '0' || s === 'false') return '否';
    }
    if (key === 'circuit_enabled' || key === 'health_check_enabled') {
      if (s === '1' || s === 'true') return '开启';
      if (s === '0' || s === 'false') return '关闭';
    }
    return s;
  }

  /** 普通表格单元格：超长文本截断，完整内容放 title */
  function cell(key, v) {
    const s = txt(key, v);
    if (s.length <= 48) return T(s);
    return '<span title="' + T(s.slice(0, 500)) + '">' + T(s.slice(0, 48)) + '…</span>';
  }

  function columns(items) {
    const cols = [];
    (items || []).forEach(it => {
      Object.keys(it || {}).forEach(k => { if (cols.indexOf(k) === -1) cols.push(k); });
    });
    return cols;
  }

  function table(items, emptyText, extraHead, extraCell) {
    const list = items || [];
    if (!list.length) {
      return '<table><tbody><tr><td class="empty">' + T(emptyText || '没有记录') + '</td></tr></tbody></table>';
    }
    const cols = columns(list);
    const head = cols.map(k => '<th>' + T(label(k)) + '</th>').join('') + (extraHead || '');
    const body = list.map(it => '<tr>'
      + cols.map(k => '<td>' + cell(k, it[k]) + '</td>').join('')
      + (extraCell ? extraCell(it) : '') + '</tr>').join('');
    return '<table><thead><tr>' + head + '</tr></thead><tbody>' + body + '</tbody></table>';
  }

  function kv(map) {
    const obj = map || {};
    const keys = Object.keys(obj);
    if (!keys.length) return '<div class="empty">没有数据</div>';
    const rows = keys.map(k => '<tr><th style="width:180px;">' + T(label(k)) + '</th><td>'
      + cell(k, obj[k]) + '</td></tr>').join('');
    return '<table><tbody>' + rows + '</tbody></table>';
  }

  function idOf(it, keys) {
    for (const k of keys) {
      const n = +(it && it[k]);
      if (n > 0) return n;
    }
    return 0;
  }

  function url(route, params) {
    const q = new URLSearchParams({ route: route });
    const src = params || {};
    Object.keys(src).forEach(k => {
      const v = src[k];
      if (v !== '' && v !== null && v !== undefined) q.set(k, v);
    });
    return '/api/admin?' + q.toString();
  }

  function val(id) {
    const el = document.getElementById(id);
    return el ? String(el.value).trim() : '';
  }

  function field(prefix, name, labelText, type, opts, hint) {
    const id = prefix + name;
    let ctl;
    if (type === 'select') {
      ctl = '<select id="' + id + '">' + (opts || []).map(o => {
        const v = Array.isArray(o) ? o[0] : o;
        const t = Array.isArray(o) ? o[1] : o;
        return '<option value="' + T(v) + '">' + T(t) + '</option>';
      }).join('') + '</select>';
    } else if (type === 'number') {
      ctl = '<input type="number" min="1" id="' + id + '" placeholder="' + T(hint || labelText) + '">';
    } else if (type === 'datetime-local') {
      ctl = '<input type="datetime-local" id="' + id + '">';
    } else {
      ctl = '<input type="text" id="' + id + '" placeholder="' + T(hint || labelText) + '">';
    }
    return '<div class="mo-f" style="flex:0 1 180px;"><label for="' + id + '">' + T(labelText) + '</label>' + ctl + '</div>';
  }

  function collect(prefix, names) {
    const out = {};
    (names || []).forEach(n => {
      const v = val(prefix + n);
      if (v !== '') out[n] = v;
    });
    return out;
  }

  return { T, LBL, label, fmt, txt, cell, table, kv, idOf, url, val, field, collect };
})();
