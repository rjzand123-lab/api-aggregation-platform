/* ============================================================
   API聚合网站 · 反代凭据行「账号信息」（身份 + 积分）
    职责：反代源里「一个账号 = 一条凭据」（source_keys 一行），凭据是一大串
          JSON，光看输入框无法分辨是哪个号、剩多少积分。本模块给每行渲染：
           身份  Trae → 账号名 · UID 前 8 位；WorkBuddy → uid 前 8 位 · domain
           积分  后端 relay_account_state 的缓存（剩余/总额），一键签到后即时更新
         其它反代协议没有前端解析规则，用后端下发的 account 标签兜底。
    说明：新加/刚解析出、尚未保存的行没有后端标签与积分，按与
          common/relay-account.php 相同的规则即时解析身份；积分显示「保存后显示」前的状态。
    安全：只显示截断后的账号标识与库存积分，不显示 token；标签一律用 textContent 写入。
    依赖：无（纯 DOM）；由 source-modal-20261110-3.js 在弹窗渲染后调 mount()。

    拆分（2026-11-25）：原文件 391 行，超 200 行硬上限，按职责切成 4 个片段模块，
    本文件只保留「对外接口编排」，调用方（SourceAccountInfo.bindRow / refresh /
    mount / ...）完全不受影响：
      source-modal-account-info-label.js  凭据解析与身份标签（parse/label/protocol）
      source-modal-account-info-credit.js 积分文案（creditText/creditTitle/num）
      source-modal-account-info-sync.js   行同步（sync/refresh/bindRow/applyBulk）
      source-modal-account-info-fetch.js  查积分按钮（bindCreditButtons/fetchCreditsForRow）
    ============================================================ */
'use strict';

const SourceAccountInfo = (() => {

  /**
   * 弹窗挂载后调用：protocolHint 为源自身协议，srcId 为源 id（新增传 0）
   *
   * @param {string}   protocolHint 源自身协议
   * @param {number}   srcId        源 id（新增传 0）
   * @param {Function} [call]       (route, body) => Promise，传入则自动接线「查积分」按钮
   * @param {string}   [route]      积分路由；不传则按协议自动推导
   */
  function mount(protocolHint, srcId, call, route) {
    SourceAccountInfoSync.setFallbackProto(protocolHint);
    SourceAccountInfoFetch.setSourceId(srcId);
    document.querySelectorAll('#skey-list .skey-row').forEach(row => {
      const input = row.querySelector('.skey-val');
      row.__savedVal = input ? input.value : '';
      SourceAccountInfoCredit.readCredit(row);
      SourceAccountInfoSync.bindRow(row);
    });
    // 自动接线「查积分」按钮（此前需要调用方手动调 bindCreditButtons，
    // 而没人调 → 按钮点了没反应）
    if (typeof call === 'function') {
      SourceAccountInfoFetch.bindCreditButtons(
        call,
        route !== undefined ? route : SourceAccountInfoCredit.defaultCreditRoute(protocolHint)
      );
    }
    // 说明：「测试」按钮的接线不在 mount 里做，而在
    // source-modal-relayentry-accounts.js / 资源弹窗各自的挂载点完成——
    // 那里才拿得到模型状态数组（models），mount 只有协议与源 id。
    SourceAccountInfoSync.refresh();
  }

  return {
    // 行同步（source-modal-account-info-sync.js）
    refresh: () => SourceAccountInfoSync.refresh(),
    bindRow: row => SourceAccountInfoSync.bindRow(row),
    applyBulk: items => SourceAccountInfoSync.applyBulk(items),
    // 身份标签（source-modal-account-info-label.js）
    label: (protocol, json) => SourceAccountInfoLabel.label(protocol, json),
    // 查积分（source-modal-account-info-fetch.js）
    fetchCreditsForRow: (row, call, route) => SourceAccountInfoFetch.fetchCreditsForRow(row, call, route),
    bindCreditButtons: (call, route) => SourceAccountInfoFetch.bindCreditButtons(call, route),
    setCreditRoute: (call, route) => SourceAccountInfoFetch.setCreditRoute(call, route),
    currentSourceId: () => SourceAccountInfoFetch.currentSourceId(),
    // 积分路由推导（source-modal-account-info-credit.js）
    defaultCreditRoute: proto => SourceAccountInfoCredit.defaultCreditRoute(proto),
    mount,
  };
})();
