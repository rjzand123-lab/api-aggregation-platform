/* 请求日志 · 「诊断」列渲染（质量保障新增字段）
 *
 * 为什么单独一个文件：admin-logs-render.js 已接近 200 行上限，而这一列被
 * 「展开模式」和「合并模式明细弹窗」两处复用，抽出来两边共用一份。
 *
 * 展示原则：只显示「值得注意」的项——正常 stop / 未裁剪 / 未换身份一律不占位，
 * 避免每行糊一片；完整原文全部放进 title 提示。
 *
 * 字段来源：api/admin-routes/logs.php 的 SELECT（质量保障诊断列，见
 * docs/MODEL_QUALITY_GUARD_DESIGN.md 12.1 A 组）。
 */
'use strict';

window.LogsDiag = (() => {

  /**
   * 生成「诊断」单元格（含 1 个 <td>）
   * @param {object}   i 日志行
   * @param {Function} T 转义函数（App.esc）
   * @returns {string} HTML
   */
  function cell(i, T) {
    const bits = [];
    const up = String(i.upstream_model || '').trim();
    const model = String(i.model || '').trim();
    // 上游真实模型名：只在 model_map 改写过（或写法不同）时显示
    if (up !== '' && up !== model) {
      bits.push(`<span class="muted" title="上游实际收到的模型名">↦${T(up)}</span>`);
    }
    if (+i.trim_applied === 1) {
      bits.push(`<span class="badge warn" title="上下文超预算，已按完整轮次裁剪">裁${+i.trimmed_messages_count || 0}</span>`);
    }
    if (+i.attempt_count > 1) {
      bits.push(`<span class="muted" title="本次请求实际打了几次上游（换号/换源/清洗重试）">×${+i.attempt_count}</span>`);
    }
    if (String(i.finish_reason || '') === 'length') {
      bits.push('<span class="badge warn" title="被 max_tokens 截断，回答不完整">截断</span>');
    }
    const st = String(i.response_state || '').trim();
    if (st !== '' && st !== 'ok') {
      bits.push(`<span class="badge err" title="响应完整性状态">${T(st)}</span>`);
    }
    const pin = String(i.protocol_in || '').trim();
    if (pin !== '' && pin !== 'chat') {
      bits.push(`<span class="muted" title="客户端协议（上游统一走 chat）">${T(pin)}</span>`);
    }
    if (+i.tools_count > 0 || +i.tool_calls_count > 0) {
      bits.push(`<span class="muted" title="工具定义个数 / 响应中的工具调用个数">工具${+i.tools_count || 0}/${+i.tool_calls_count || 0}</span>`);
    }
    if (String(i.protocol_findings || '').trim() !== '') {
      bits.push(`<span class="badge err" title="协议结构校验发现：${T(i.protocol_findings)}">结构</span>`);
    }
    if (+i.model_identity_changed === 1) {
      bits.push(`<span class="badge warn" title="模型身份变更原因：${T(i.identity_change_reason || '-')}">换身份</span>`);
    }
    // 错误来源：只在失败行显示，直接回答「这个错是谁造成的」。
    //
    // 为什么必须有这一列：502/429 两种状态码**本站和上游都会产生**——
    //   502：上游真回了 502（透传） vs 我们没拿到任何响应（连接失败/客户端断开）
    //   429：上游限流（透传） vs 我们自己冷却/无源拒绝
    // 不区分的话，看到 429 会误以为上游在限流而去换源，实际是自己把源冷却了。
    const es = String(i.error_source || '').trim();
    if (es === 'upstream') {
      bits.push('<span class="badge err" title="上游返回的错误，本站透传（要换源或等上游恢复）">上游</span>');
    } else if (es === 'platform') {
      bits.push('<span class="badge warn" title="本站自己拒绝（冷却/无可用源/参数校验），不是上游故障">本站</span>');
    } else if (es === 'network') {
      bits.push('<span class="badge err" title="没拿到上游响应：连接失败、超时或客户端主动断开">网络</span>');
    }
    const tip = [
      '上游模型：' + (up || '-'),
      '消息条数：' + (+i.messages_count || 0) + '（实际发送字符 ' + (+i.prompt_chars_sent || 0) + '）',
      '协议：' + (pin || '-') + ' → ' + (String(i.protocol_out || '').trim() || '-'),
      '尝试次数：' + (+i.attempt_count || 0),
      '结束原因：' + (String(i.finish_reason || '').trim() || '-'),
      '响应状态：' + (st || '-'),
      '裁剪：' + (+i.trim_applied === 1 ? ('是，裁掉 ' + (+i.trimmed_messages_count || 0) + ' 条') : '否'),
      '身份变更：' + (+i.model_identity_changed === 1 ? (String(i.identity_change_reason || '').trim() || '是') : '否'),
      '参数档案：' + (String(i.parameter_profile || '').trim() || '-'),
      '协议校验：' + (String(i.protocol_findings || '').trim() || '无'),
      '错误来源：' + ({upstream:'上游返回（透传）',platform:'本站产生',network:'网络/客户端断开'}[es] || '未判定'),
    ].join('\n');
    return `<td class="muted" style="max-width:280px;line-height:1.7;" title="${T(tip)}">`
      + (bits.length ? bits.join(' ') : '<span class="muted">—</span>') + '</td>';
  }

  /** 兜底单元格：字段缺失（老日志/接口未返回）时保持列数对齐 */
  const empty = () => '<td class="muted">—</td>';

  return { cell, empty };
})();