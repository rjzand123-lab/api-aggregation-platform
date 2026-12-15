/* 请求日志 · 参数摘要列：把参数档案串解析成人类可读的标签。
   数据源是库里已有的 parameter_profile（形如 think:1,maxtok:50000,tools:keep），
   不需要打开请求落盘——这些摘要本来就在每条记录上。 */
'use strict';

window.LogsParams = (() => {

  /** 键 → 展示名 */
  const LABELS = {
    think: '思考',
    thinkmode: '思考模式',
    maxtok: '最大输出',
    tools: '工具',
    effort: '推理强度',
    rf: '输出格式',
    tc: '工具选择',
    temp: '温度',
    topp: 'top_p',
    pres: '存在惩罚',
    freq: '频率惩罚',
    tempf: 'top_k',
    seed: '随机种子',
    n: '条数',
    stream: '流式',
    stop: '停止词',
  };

  const THINKMODE = { '0': '自动', '1': '总是', '2': '从不' };
  const TOOLS = { keep: '保留', keep0: '空列表', drop: '摘除', none: '无' };

  /** 解析参数档案串 → [{key, label, value}]（解析不出就返回空数组） */
  function parse(profile) {
    const s = String(profile || '').trim();
    if (s === '') return [];
    const out = [];
    s.split(',').forEach(part => {
      const i = part.indexOf(':');
      if (i <= 0) return;
      const k = part.slice(0, i).trim();
      const v = part.slice(i + 1).trim();
      if (!LABELS[k]) return;
      out.push({ key: k, label: LABELS[k], value: pretty(k, v) });
    });
    return out;
  }

  /** 值的人类可读化（开关类翻成中文，数量类加单位） */
  function pretty(key, v) {
    if (key === 'think') return v === '1' ? '开' : '关';
    if (key === 'thinkmode') return THINKMODE[v] || v;
    if (key === 'tools') return TOOLS[v] || v;
    if (key === 'maxtok') return (+v >= 1000 ? (Math.round(+v / 1000) + 'k') : v);
    if (key === 'stream') return v === '1' ? '开' : '关';
    // 字面 "none"/"null" 是「没设」，显示成原文会让人以为是某种取值
    if (v === 'none' || v === 'null' || v === '') return '默认';
    return v;
  }

  /** 参数摘要单元格（含 1 个 <td>）。做成列表一列而不是提示文字：看参数是高频动作，藏在 title 里等于没显示。 */
  function cell(i, T) {
    const items = parse(i.parameter_profile);
    if (items.length === 0) {
      return '<td class="muted">—</td>';
    }
    const tags = items.map(p =>
      '<span class="param-tag"><span class="param-k">' + T(p.label) + '</span>'
      + '<span class="param-v">' + T(p.value) + '</span></span>'
    ).join('');
    return '<td class="param-cell" title="' + T(String(i.parameter_profile || '')) + '">' + tags + '</td>';
  }

  return { cell, parse };
})();
