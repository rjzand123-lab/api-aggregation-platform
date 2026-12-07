/* ============================================================
   管理后台 · 请求日志（admin/logs.html）- 筛选表单
   ------------------------------------------------------------
   从 admin-logs.js 拆出（2026-11-26 扩展筛选后，主文件会超 200 行硬上限）。
   职责：① 生成筛选表单 HTML ② 读表单值 → 筛选对象 ③ 值 → 查询串。

   字段与后端 internal/httpsrv/admin-logs-filters.go 的 logCond* 一一对应：
     source / status / key / q          原有四项
     from / to                          接收时间范围（datetime-local）
     code                               状态码（429 / 500-599 / 5xx）
     error_source                       错误来源（upstream/platform/network）
     proto                              协议（入站或出站任一命中）
     stream                             是否流式
     attempt_min                        尝试次数下限
     diag                               诊断类（裁剪 / 身份改写 / 重试）
   ============================================================ */
'use strict';

const LogsFilterForm = (() => {

  /** 下拉选项：值与后端白名单逐字一致，改一处必须同步两处 */
  const ERROR_SOURCES = [
    ['', '全部'],
    ['upstream', '上游返回错误'],
    ['platform', '本站拒绝'],
    ['network', '网络/超时'],
  ];
  const PROTOCOLS = ['', 'chat', 'openai', 'anthropic', 'responses', 'trae', 'workbuddy', 'kiro', 'gemini-cli', 'qoder', 'qwen-code', 'iflow'];
  const DIAGS = [
    ['', '全部'],
    ['trim', '发生过上下文裁剪'],
    ['identity', '发生过模型身份改写'],
    ['any', '任一诊断异常（含重试）'],
  ];

  // 转义直接用 common.js 的 App.esc（2026-12-07 重复代码自查：原包装只是
  // 把 null/undefined 折成空串，App.esc 本身就是这个语义）
  const esc = App.esc;

  /** 一个筛选字段的外壳：标签 + 控件，统一宽度与对齐 */
  function field(label, inner, minW) {
    return '<div style="min-width:' + (minW || 130) + 'px;"><label>' + esc(label) + '</label>' + inner + '</div>';
  }

  function selectHtml(name, opts, cur) {
    return '<select name="' + name + '" id="f-' + name + '">' + opts.map(([v, t]) =>
      '<option value="' + esc(v) + '"' + (String(cur || '') === String(v) ? ' selected' : '') + '>' + esc(t) + '</option>'
    ).join('') + '</select>';
  }

  /**
   * 生成整个筛选表单
   * @param {object} d 后端返回（sources / keys）
   * @param {object} f 当前筛选状态
   * @returns {string} HTML
   */
  function html(d, f) {
    const srcOpts = [['0', '全部']].concat((d.sources || []).map(s => [String(s.id), s.name]));
    const keyOpts = [['0', '全部']].concat((d.keys || []).map(k => [String(k.id), k.name]));
    const statusOpts = [['-1', '全部'], ['1', '成功'], ['0', '失败']];
    return `
      <form id="log-filter" class="log-filter">
        <div class="log-filter-row">
          ${field('API源', selectHtml('source', srcOpts, f.source || 0), 150)}
          ${field('状态', selectHtml('status', statusOpts, f.status === undefined ? -1 : f.status), 110)}
          ${field('密钥', selectHtml('key', keyOpts, f.key || 0), 140)}
          ${field('模型包含', '<input type="text" name="q" id="f-q" value="' + esc(f.q || '') + '" placeholder="模糊匹配">', 130)}
          ${field('状态码', '<input type="text" name="code" id="f-code" value="' + esc(f.code || '') + '" placeholder="429 / 500-599 / 5xx">', 160)}
        </div>
        <div class="log-filter-row">
          ${field('接收时间起', '<input type="datetime-local" name="from" id="f-from" value="' + esc(f.from || '') + '">', 175)}
          ${field('接收时间止', '<input type="datetime-local" name="to" id="f-to" value="' + esc(f.to || '') + '">', 175)}
          ${field('错误来源', selectHtml('error_source', ERROR_SOURCES, f.error_source || ''), 140)}
          ${field('协议（入/出站）', selectHtml('proto', PROTOCOLS.map(p => [p, p || '全部']), f.proto || ''), 140)}
          ${field('是否流式', selectHtml('stream', [['', '全部'], ['1', '流式'], ['0', '非流式']], f.stream === undefined ? '' : f.stream), 110)}
        </div>
        <div class="log-filter-row">
          ${field('尝试次数≥', '<input type="number" name="attempt_min" id="f-attempt_min" min="1" max="99" value="' + esc(f.attempt_min || '') + '" placeholder="如 2 看重试">', 130)}
          ${field('质量诊断', selectHtml('diag', DIAGS, f.diag || ''), 170)}
          <div style="display:flex;gap:8px;align-items:flex-end;margin-left:auto;">
            <button class="btn" type="submit">筛选</button>
            <button class="btn ghost" type="button" id="f-reset">重置</button>
            <button class="btn ghost" type="button" id="btn-purge">清理日志</button>
          </div>
        </div>
      </form>`;
  }

  /** 读表单 → 筛选对象（空值一律不写，避免生成无意义参数） */
  function read() {
    const val = id => {
      const el = document.getElementById('f-' + id);
      return el ? String(el.value).trim() : '';
    };
    const out = {};
    const source = val('source'), status = val('status'), key = val('key'), q = val('q');
    if (source && source !== '0') out.source = source;
    if (status !== '' && status !== '-1') out.status = +status;
    if (key && key !== '0') out.key = key;
    if (q) out.q = q;
    const code = val('code');
    if (code) out.code = code;
    const from = val('from'), to = val('to');
    if (from) out.from = from;
    if (to) out.to = to;
    const es = val('error_source');
    if (es) out.error_source = es;
    const proto = val('proto');
    if (proto) out.proto = proto;
    const stream = val('stream');
    if (stream !== '') out.stream = stream;
    const att = val('attempt_min');
    if (att) out.attempt_min = att;
    const diag = val('diag');
    if (diag) out.diag = diag;
    return out;
  }

  /** 筛选对象 → 查询串片段数组（不含 group/page） */
  function queryParts(f) {
    const parts = [];
    Object.keys(f).forEach(k => {
      const v = f[k];
      if (v === undefined || v === null || v === '') return;
      // from/to 里的 ':' 与 '+' 必须编码；其余值同样统一编码，避免 & # 截断
      parts.push(k + '=' + encodeURIComponent(v));
    });
    return parts;
  }

  return { html, read, queryParts };
})();
