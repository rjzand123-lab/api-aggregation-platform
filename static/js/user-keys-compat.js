/* ============================================================
   个人中心 · 密钥「字段兼容」弹窗
   职责：让用户自己选「上游不支持某参数时怎么办」的三档策略。

   为什么用户端也要有（2026-11-23）：
   网关默认是「仅转换」——转不了就原样发送，上游报错原样回传。
   这时用户会看到 400，错误文案里会引导他来改这个开关。
   开关只放在管理端的话，普通用户无从下手，等于把问题丢回给他。

   三档语义见后端 internal/app/field_compat.go，此处只做界面与提交。
   独立成文件的原因同管理端：本项目约定单 JS 文件 <200 行、按职责拆分。
   ============================================================ */
'use strict';

window.UserKeyCompat = (() => {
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

  function compatOf(k) {
    const c = (k && k.compat) || {};
    return { mode: c.mode || 'convert_only', fields: c.fields || {} };
  }

  function options(list, current) {
    return list.map(o =>
      `<option value="${o.key}"${o.key === current ? ' selected' : ''} title="${T(o.tip)}">${T(o.label)}</option>`
    ).join('');
  }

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

  function open(key) {
    const { loadKeys } = window.UserKeysCtx;
    const cur = compatOf(key);
    const close = App.modal(`
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>字段兼容 · ${T(key.name || '')}</h3>
        <p class="modal-sub">
          网关会自动识别你发的字段与上游的能力并做转换。<br>
          这里决定的是<b>「转换不了的时候怎么办」</b>——三档都会先尝试转换。<br><br>
          <b>仅转换</b>：转不了就原样发送，由上游裁决，报错也原样回给你（默认）；<br>
          <b>转换 + 保底</b>：转不了就丢弃该字段，保证请求一定能跑通；<br>
          <b>原样透传</b>：完全不转换，你发什么就发什么。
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
      Api.call('/api/user.php?route=key_compat_set', {
        method: 'POST', csrf: true,
        body: { id: +key.id, mode: form.mode.value, fields },
      }).then(() => {
        close();
        App.flash('字段兼容策略已保存');
        loadKeys();
      }).catch(e => App.flash('保存失败：' + (e && e.message ? e.message : e), 'error'));
    });
  }

  // 列表里那一列的简短展示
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
