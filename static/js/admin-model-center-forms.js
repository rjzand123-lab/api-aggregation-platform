/* 模型中心 · 新增/编辑表单（能力定义 / 模型版本 / 上游模型 / 价格版本） */
'use strict';

window.ModelCenterForms = (() => {
  const { T, val, scopeOpts, opts, parseJsonField, openForm } = window.ModelCenterUtil;
  const W = 'style="width:100%;"';
  const VER_STATUS = [[1, '当前（1）'], [0, '历史（0）']];
  const UP_STATUS = [[1, '启用（1）'], [0, '停用（0）']];
  const SOURCES = [['manual', 'manual（手工维护）'], ['probe', 'probe（探测得到）'], ['declared', 'declared（上游声明）']];

  function block(label, control, note) {
    return '<div style="margin-bottom:12px;"><label style="display:block;margin-bottom:4px;">'
      + T(label) + '</label>' + control
      + (note ? '<div class="hint" style="margin:4px 0 0;">' + T(note) + '</div>' : '') + '</div>';
  }

  function desc(text) {
    return '<p class="mo-desc">' + T(text) + '</p>';
  }

  function input(id, type, value, extra) {
    return '<input type="' + T(type) + '" id="' + T(id) + '" ' + W
      + ' value="' + T(value == null ? '' : value) + '"' + (extra || '') + '>';
  }

  function select(id, options) {
    return '<select id="' + T(id) + '" ' + W + '>' + options + '</select>';
  }

  function textarea(id, value) {
    return '<textarea id="' + T(id) + '" rows="5" ' + W + '>' + T(value || '') + '</textarea>';
  }

  function openDefinitions(row, onSaved) {
    const d = row || { model_key: '', scope: 'public', capabilities: '{}', params: '{}', source: 'manual' };
    const body = desc('登记某个模型键具备的能力与参数；能力配置和参数配置都填 JSON 对象，例如 {"vision":true}。')
      + block('模型键（model_key，必填）', input('mc-fd-key', 'text', d.model_key, ' placeholder="如 gpt-4o"'))
      + block('适用范围（scope）', select('mc-fd-scope', scopeOpts(d.scope || 'public', false)),
        'public 表示对外公共模型，upstream 表示上游侧模型。')
      + block('能力配置 capabilities（JSON 对象）', textarea('mc-fd-cap', d.capabilities),
        '描述模型支持的能力，如 {"vision":true,"tools":true,"thinking":true}。')
      + block('参数配置 params（JSON 对象）', textarea('mc-fd-params', d.params),
        '描述模型的默认参数或限制，如 {"max_tokens":8192}。')
      + block('数据来源（source）', select('mc-fd-source', opts(SOURCES, d.source || 'manual')));
    openForm(row ? '编辑能力定义' : '新增能力定义', body, async () => {
      const key = val('mc-fd-key');
      if (!key) return '模型键不能为空';
      const cap = parseJsonField(val('mc-fd-cap'), 'capabilities');
      if (!cap.ok) return cap.msg;
      const par = parseJsonField(val('mc-fd-params'), 'params');
      if (!par.ok) return par.msg;
      const payload = {
        model_key: key, scope: val('mc-fd-scope'),
        capabilities: cap.val, params: par.val, source: val('mc-fd-source'),
      };
      if (row && row.id) payload.id = +row.id;
      await Api.call('/api/admin?route=model_definitions_save', { method: 'POST', csrf: true, body: payload });
      onSaved();
      return '';
    }, '已保存能力定义');
  }

  function openVersions(row, onSaved) {
    const d = row || {
      model_key: '', scope: 'upstream', version: '', status: 1,
      capabilities_def_id: null, effective_from: null, effective_to: null,
    };
    const body = desc('给模型键登记一个版本标识和生效时间段；一般同一个模型键只有一个「当前」版本。')
      + block('模型键（model_key，必填）', input('mc-fv-key', 'text', d.model_key, ' placeholder="如 gpt-4o"'))
      + block('适用范围（scope）', select('mc-fv-scope', scopeOpts(d.scope || 'upstream', false)))
      + block('版本标识（version，必填）', input('mc-fv-ver', 'text', d.version, ' placeholder="如 2026-01"'))
      + block('状态', select('mc-fv-status', opts(VER_STATUS, d.status == null ? 1 : d.status)),
        '当前=参与对外展示；历史=仅保留记录。')
      + block('关联能力定义 ID（可空）', input('mc-fv-def', 'number',
        d.capabilities_def_id == null ? '' : d.capabilities_def_id, ' min="1"'),
      '填写「能力定义」标签页里对应行的编号。')
      + block('生效开始（YYYY-MM-DD HH:MM:SS，可空）', input('mc-fv-from', 'text', d.effective_from || ''))
      + block('生效结束（可空）', input('mc-fv-to', 'text', d.effective_to || ''));
    openForm(row ? '编辑模型版本' : '新增模型版本', body, async () => {
      const key = val('mc-fv-key');
      if (!key) return '模型键不能为空';
      const ver = val('mc-fv-ver');
      if (!ver) return '版本标识不能为空';
      const payload = {
        model_key: key, scope: val('mc-fv-scope'), version: ver,
        status: +val('mc-fv-status'),
        effective_from: val('mc-fv-from'), effective_to: val('mc-fv-to'),
      };
      const did = val('mc-fv-def');
      if (did) {
        if (!/^\d+$/.test(did) || +did <= 0) return '能力定义 ID 必须是大于 0 的整数';
        payload.capabilities_def_id = +did;
      }
      if (row && row.id) payload.id = +row.id;
      await Api.call('/api/admin?route=model_versions_save', { method: 'POST', csrf: true, body: payload });
      onSaved();
      return '';
    }, '已保存模型版本');
  }

  function openUpstream(row, onSaved) {
    const d = row || {
      provider_id: '', upstream_name: '', channel_id: null, display_name: '', status: 1,
    };
    const body = desc('登记供应商（及可选渠道）上真实存在的上游模型名，后续模型绑定和能力快照会引用它。')
      + block('供应商 ID（必填）', input('mc-fu-pid', 'number',
        d.provider_id || '', ' min="1" placeholder="对应「供应商管理」的编号"'),
      '数字，对应「供应商管理」页里的供应商编号。')
      + block('上游模型名（upstream_name，必填）', input('mc-fu-name', 'text',
        d.upstream_name, ' placeholder="上游接口里实际使用的模型名"'))
      + block('渠道 ID（可空）', input('mc-fu-cid', 'number',
        d.channel_id == null ? '' : d.channel_id, ' min="1"'),
      '留空表示该供应商下通用（不限定具体渠道）。')
      + block('展示名（display_name，可空）', input('mc-fu-dname', 'text', d.display_name || ''),
        '仅用于界面展示，不参与调度匹配。')
      + block('状态', select('mc-fu-status', opts(UP_STATUS, d.status == null ? 1 : d.status)));
    openForm(row ? '编辑上游模型' : '新增上游模型', body, async () => {
      const pid = val('mc-fu-pid');
      if (!/^\d+$/.test(pid) || +pid <= 0) return '供应商 ID 必须是大于 0 的整数';
      const name = val('mc-fu-name');
      if (!name) return '上游模型名不能为空';
      const payload = {
        provider_id: +pid, upstream_name: name,
        display_name: val('mc-fu-dname'), status: +val('mc-fu-status'),
      };
      const cid = val('mc-fu-cid');
      if (cid) {
        if (!/^\d+$/.test(cid) || +cid <= 0) return '渠道 ID 必须是大于 0 的整数';
        payload.channel_id = +cid;
      }
      if (row && row.id) payload.id = +row.id;
      await Api.call('/api/admin?route=upstream_models_save', { method: 'POST', csrf: true, body: payload });
      onSaved();
      return '';
    }, '已保存上游模型');
  }

  function openPrices(row, onSaved) {
    const d = row || {
      model_key: '', scope: 'public', price_rule_id: '', version: '',
      effective_from: '', effective_to: '',
    };
    const body = desc('把模型键绑定到一条价格规则并约定生效时间；单价本身在「费率规则」页维护，这里只填规则 ID。')
      + block('模型键（model_key，必填）', input('mc-fp-key', 'text',
        d.model_key, ' placeholder="如 gpt-4o"'))
      + block('适用范围（scope）', select('mc-fp-scope', scopeOpts(d.scope || 'public', false)))
      + block('价格规则 ID（必填）', input('mc-fp-prid', 'number',
        d.price_rule_id || '', ' min="1" placeholder="费率规则页里的规则编号"'))
      + block('版本标识（version，可空）', input('mc-fp-ver', 'text', d.version || ''))
      + block('生效开始（必填，YYYY-MM-DD HH:MM:SS）', input('mc-fp-from', 'text', d.effective_from || ''))
      + block('生效结束（可空）', input('mc-fp-to', 'text', d.effective_to || ''));
    openForm(row ? '编辑价格版本' : '新增价格版本', body, async () => {
      const key = val('mc-fp-key');
      if (!key) return '模型键不能为空';
      const prid = val('mc-fp-prid');
      if (!/^\d+$/.test(prid) || +prid <= 0) return '价格规则 ID 必须是大于 0 的整数';
      const from = val('mc-fp-from');
      if (!from) return '生效开始时间不能为空';
      const payload = {
        model_key: key, scope: val('mc-fp-scope'), price_rule_id: +prid,
        version: val('mc-fp-ver'), effective_from: from, effective_to: val('mc-fp-to'),
      };
      if (row && row.id) payload.id = +row.id;
      await Api.call('/api/admin?route=model_price_versions_save', { method: 'POST', csrf: true, body: payload });
      onSaved();
      return '';
    }, '已保存价格版本');
  }

  return { openDefinitions, openVersions, openUpstream, openPrices };
})();
