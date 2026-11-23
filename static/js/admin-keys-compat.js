/* ============================================================
   管理后台 · 密钥字段兼容策略弹窗
   职责：只负责「上游不支持某字段时怎么办」的配置界面与提交。
   依赖：App.modal / App.flash、Api.call、AdminCommon。

   为什么需要单独一个文件（而不是塞进 admin-keys.js）：
   兼容策略涉及三个语义 × 三种策略的组合，还有说明文案，
   塞进列表控制文件会让那个文件既管列表又管弹窗，职责混杂。
   本项目约定单个 JS 文件不超过 200 行、按功能拆分。

   背景：上游不一定支持客户端发来的所有字段（典型是「思考控制」）。
   网关不能悄悄替用户决定「舍弃还是报错」——静默舍弃会让客户端
   拿到与预期相反的结果（要关思考却拿到思考结果），比直接报错更难发现。
   因此把这个决定权交给密钥级别的配置。
   ============================================================ */
'use strict';

window.AdminKeyCompat = (() => {
  const T = App.esc;

  // 可配置的语义（与后端 FieldSemantic 对齐）
  const SEMANTICS = [
    { key: 'thinking', label: '思考控制', tip: '客户端的 reasoning_effort / thinking / enable_thinking 等' },
    { key: 'max_tokens', label: '输出上限', tip: 'max_tokens / max_completion_tokens 等三种写法' },
    { key: 'stop', label: '停止词', tip: 'stop / stop_sequences' },
  ];

  const MODES = [
    {
      key: 'convert_only', label: '仅转换（默认）',
      tip: '转换成上游认的形态；转不了就原样发送，由上游裁决（可能报错）',
    },
    {
      key: 'ensure', label: '转换 + 保底',
      tip: '先转换成上游认的形态；实在转不了就丢弃该字段，保证请求能跑通',
    },
    {
      key: 'passthrough', label: '原样透传',
      tip: '完全不转换，客户端发什么就发什么；上游报错原样回传',
    },
  ];

  // 读取该密钥当前配置（后端 keys 接口已回传 compat）
  function compatOf(k) {
    const c = (k && k.compat) || {};
    return { mode: c.mode || 'convert_only', fields: c.fields || {} };
  }

  // 下拉选项 HTML
  function options(list, current) {
    return list.map(o =>
      `<option value="${o.key}"${o.key === current ? ' selected' : ''} title="${T(o.tip)}">${T(o.label)}</option>`
    ).join('');
  }

  // 逐字段覆盖行：留空表示「跟随总开关」
  function fieldRows(fields) {
    return SEMANTICS.map(s => `
      <tr>
        <td title="${T(s.tip)}">${T(s.label)}</td>
        <td>
          <select name="f_${s.key}">
            <option value=""${!fields[s.key] ? ' selected' : ''}>跟随总开关</option>
            ${options(MODES, fields[s.key] || '')}
          </select>
        </td>
      </tr>`).join('');
  }

  function open(k) {
    const cur = compatOf(k);
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>字段兼容策略 · ${T(k.name)}</h3>
        <p class="modal-sub">
          网关会自动识别客户端字段与上游能力并做转换。<br>
          这里决定的是<b>「转换不了的时候怎么办」</b>——三档都会先尝试转换。<br><br>
          <b>仅转换</b>：转不了就原样发送，由上游裁决，报错也原样回给你（默认）；<br>
          <b>转换 + 保底</b>：转不了就丢弃该字段，保证请求一定能跑通；<br>
          <b>原样透传</b>：完全不转换，客户端发什么就发什么。
        </p>
        <form id="compat-form">
          <label>总策略</label>
          <select name="mode">${options(MODES, cur.mode)}</select>

          <label style="margin-top:12px;">逐字段覆盖（可选）</label>
          <table style="width:100%;">
            <tr><th style="width:40%;">字段</th><th>该字段的策略</th></tr>
            ${fieldRows(cur.fields)}
          </table>
          <p class="modal-sub" style="margin-top:8px;">
            逐字段设置优先于总策略；留「跟随总开关」表示沿用上面的总策略。
          </p>

          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`);

    const form = document.getElementById('compat-form');
    form.addEventListener('submit', ev => {
      ev.preventDefault();
      const fields = {};
      SEMANTICS.forEach(s => {
        const v = form['f_' + s.key].value;
        if (v) fields[s.key] = v; // 空 = 跟随总开关，不下发
      });
      Api.call('/api/admin.php?route=key_compat_set', {
        method: 'POST', csrf: true,
        body: { id: +k.id, mode: form.mode.value, fields },
      }).then(() => {
        close();
        App.flash('兼容策略已保存');
        if (window.AdminKeysReload) window.AdminKeysReload();
      }).catch(e => App.flash('保存失败：' + (e && e.message ? e.message : e), 'error'));
    });
  }

  // 列表里那一行的简短展示
  function badge(k) {
    const c = compatOf(k);
    const n = Object.keys(c.fields || {}).length;
    const tip = n > 0 ? `总策略 + ${n} 个字段单独覆盖` : '全部字段按此策略处理';
    if (c.mode === 'passthrough') {
      return `<span class="badge off" title="${T(tip)}">透传</span>`;
    }
    if (c.mode === 'ensure') {
      return `<span class="badge on" title="${T(tip)}">转换+保底</span>`;
    }
    return `<span class="badge mid" title="${T(tip)}">仅转换</span>`;
  }

  return { open, badge };
})();
