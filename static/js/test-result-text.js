/* ============================================================
   渠道测试结果文案（test-result-text.js）
   ------------------------------------------------------------
   source-modal-account-test.js（账号凭据区逐行测试）与
   admin-relay-trae-test.js（Trae 专用测试）各自抄了一份逐字相同的
   describe(r)：把测试接口返回的 {ok, model, ms, reply, reason,
   error_code, http} 拼成「✓ 可用 · 模型 · 1200ms · 回复「…」」或
   「✗ 不可用 · … · 原因（code …）（HTTP …）」（2026-12-07 重复代码自查）。

   为什么抽出来：这两处展示的是**同一件事**——一次连通性测试的结果。
   文案一旦漂移，用户会在两个入口看到对同一次失败的不同解释。
   本文件不碰 DOM、不发请求，只做字符串拼装，因此谁先加载都不影响。

   加载顺序：必须早于调用方（yqapi/sources.html）。
   ============================================================ */
'use strict';

window.TestResult = (() => {

  /**
   * 测试结果 → 展示文案
   * @param {object} r 后端 /test 返回体
   * @returns {{text: string, bad: boolean}}
   */
  function describe(r) {
    if (!r) return { text: '测试没有返回结果', bad: true };
    const model = r.model || '—';
    const ms = (r.ms === null || r.ms === undefined) ? '—' : r.ms + 'ms';
    if (r.ok) {
      const reply = (r.reply || '').trim();
      return {
        text: '✓ 可用 · ' + model + ' · ' + ms + (reply ? ' · 回复「' + reply + '」' : ''),
        bad: false
      };
    }
    let why = r.reason || '未知原因';
    if (r.error_code) why += '（code ' + r.error_code + '）';
    if (r.http && r.http !== 200) why += '（HTTP ' + r.http + '）';
    // 管理端测试结果带完整上游原文（raw_body），一并展示便于排查；
    // 用户端后端不返回 raw_body，这里自然为空。
    const raw = typeof r.raw_body === 'string' ? r.raw_body.trim() : '';
    const tail = raw ? '｜上游原文：' + raw : '';
    return { text: '✗ 不可用 · ' + model + ' · ' + ms + ' · ' + why + tail, bad: true };
  }

  return { describe };
})();
