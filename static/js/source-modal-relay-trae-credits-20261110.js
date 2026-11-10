/* ============================================================
   反代弹窗 · Trae 积分默认展示
   职责：打开面板 / 解析出新凭据后自动查一次剩余积分，写进 #relay-trae-bill-tip。
   为什么要独立文件：这是「默认可见」的展示逻辑，和上传解析、模型导入无关，
   也避免主面板文件超 200 行。
   依赖：由 RelayTrae.bind 注入 call / currentCred
   ============================================================ */
'use strict';

const RelayTraeCredits = (() => {
  /**
   * @param {{call:Function, currentCred:Function}} c
   * @returns {{show:Function}}
   */
  function create(c) {
    const call = c.call;
    const currentCred = c.currentCred;

    async function show() {
      const cred = currentCred();
      const bill = document.getElementById('relay-trae-bill-tip');
      if (!cred || !bill) return;
      bill.style.display = 'block';
      bill.textContent = '正在读取剩余积分…';
      try {
        const r = await call('trae_credits', { credential: cred });
        const bits = [];
        if (r.remain !== null && r.remain !== undefined) bits.push('剩余 ' + r.remain);
        if (r.total !== null && r.total !== undefined) bits.push('总额 ' + r.total);
        if (r.consumed !== null && r.consumed !== undefined) bits.push('已用 ' + r.consumed);
        bill.textContent = bits.length ? bits.join(' · ') : (r.message || '未返回额度信息');
      } catch (e) {
        bill.textContent = '积分读取失败：' + e.message;
      }
    }

    return { show };
  }

  return { create };
})();
