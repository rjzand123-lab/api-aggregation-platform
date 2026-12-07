/* ============================================================
   密钥「字段兼容」弹窗 · 共用片段（key-compat-ui.js）
   ------------------------------------------------------------
   管理端 admin-keys-compat.js 与用户端 user-keys-compat.js 是同一套界面：
   三档策略（仅转换 / 转换+保底 / 原样透传）× 三种语义（思考/输出上限/停止词）
   的下拉、逐字段覆盖行、列表徽标，两边函数体逐字相同（2026-12-07 重复代码自查）。
   差异只在对外对象名（AdminKeyCompat / UserKeyCompat）、提交接口与几句文案，
   那部分留在各自文件里。

   为什么不并进 common.js：这些函数引用 SEMANTICS/MODES 两张表，
   并拼一段弹窗专用 HTML，属于「字段兼容」这一个业务域；放进 App 会把
   通用工具集变成杂物间，且 common.js 会顶到 200 行目标线。

   依赖：common.js（App.esc）。两个页面都已加载 common.js，且本文件
   必须排在 admin-keys-compat.js / user-keys-compat.js 之前。
   ============================================================ */
'use strict';

window.KeyCompatUI = (() => {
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

  /** 读取该密钥当前配置（后端 keys 接口已回传 compat） */
  function compatOf(k) {
    const c = (k && k.compat) || {};
    return { mode: c.mode || 'convert_only', fields: c.fields || {} };
  }

  /** 下拉选项 HTML */
  function options(list, current) {
    return list.map(o =>
      `<option value="${o.key}"${o.key === current ? ' selected' : ''} title="${T(o.tip)}">${T(o.label)}</option>`
    ).join('');
  }

  /** 逐字段覆盖行：留空表示「跟随总开关」 */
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

  /** 列表里那一列的简短徽标 */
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

  return { SEMANTICS, MODES, compatOf, options, fieldRows, badge };
})();
