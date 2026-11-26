/* ============================================================
   API聚合网站 · 反代接口面板「内联挂载」
   ------------------------------------------------------------
   本文件从 source-modal-relay.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件            反代专用弹窗的内联挂载（mountInline）
     -proto.js         协议 → 面板模块映射与协议清单
     主文件            面板壳 HTML / 协议切换 / 事件接线（对外接口不变）

   为什么单独一个文件：这一段集中了「凭据回填 / 新增账号行 / 协议变更联动
   账号信息-设备-批量操作 / 名称自动带出」四组副作用，是反代弹窗最容易踩坑的
   一块，单独成文件便于对照排查。
   依赖：App.flash、Api.call、SourceAccountInfo / SourceAccountDevice /
        SourceAccountBulk（均按 typeof 判断，缺失时降级）
   ============================================================ */
'use strict';

const SourceModalRelayInline = (() => {

  /**
   * 内联挂载（反代专用弹窗调用）：直接把面板放进 #pane-relay 并接线。
   *
   * 与旧 mountTabs 的区别：不再需要「普通接口 / 反代接口」Tab，
   * 也不再依赖隐藏的普通面板承载「名称 / base_url」输入框——
   * 那些字段现在由反代弹窗自己明面渲染（见 source-modal-relayentry.js）。
   * 因此这里不做任何 DOM 隐藏/disabled 的补偿动作，逻辑只有一条直线。
   *
   * @param {object} c    需要提供：apiBase / src / rows / mergeModels / models / isEdit
   * @param {object} deps { html, bind, getCtx }——面板壳与接线由主模块提供
   */
  function mountInline(c, deps) {
    const { html, bind, getCtx } = deps;
    const pane = document.getElementById('pane-relay');
    if (!pane) {
      console.error('[source-modal-relay] 找不到 #pane-relay，反代弹窗结构异常');
      return;
    }
    const srcProtocol = (c.src && c.src.protocol) || '';
    pane.innerHTML = html();

    // 当前源 id（0 = 新增未保存）：设备号更换、签到与积分设置都要它
    const sourceId = () => (c.src && c.src.id ? Number(c.src.id) : 0);

    // 区分「登录/扫码拿到新凭据」与「在凭据框里手动输入」：后者每敲一键都会回调，
    // 若一律追加会刷出一堆账号行。捕获阶段打标，输入事件结束即复位。
    let manualTyping = false;
    pane.addEventListener('input', ev => {
      if (ev.target && ev.target.id === 'relay-cred') {
        manualTyping = true;
        setTimeout(() => { manualTyping = false; }, 0);
      }
    }, true);

    bind({
      apiBase: c.apiBase,
      srcProtocol,
      existingKey: c.rows && c.rows[0] ? (c.rows[0].key_value || '') : '',
      sourceId,
      firstEnabledModel: () => (c.models.find(m => m.on) || {}).id || '',
      onModels: list => { if (c.mergeModels) c.mergeModels(list); },
      onCredential: (json, note) => {
        const list = document.getElementById('skey-list');
        if (!list) return;

        // 列表为空（新增渠道、或用户删光了所有行）时先建一行。
        //
        // 这就是「上传解析成功但账号列表里看不到账号」的真正原因：
        // 原实现直接 `if (!first) return`，而新增渠道时 #skey-list 里
        // 一个 .skey-row 都没有 → first 为 null → 直接返回，凭据既不填入
        // 也不建行，界面上什么都没发生（连报错都没有）。
        //
        // 修法：没有行就点一次「＋ 添加账号」，复用既有的建行逻辑
        // （它会把身份/积分/设备/签到子模块一并挂好），再取第一行。
        let first = list.querySelector('.skey-row .skey-val');
        if (!first) {
          const add = document.getElementById('skey-add');
          if (add) add.click();
          first = list.querySelector('.skey-row .skey-val');
        }
        if (!first) return;

        // 第一行已有值且这次是登录/扫码拿到的新凭据 → 追加一行账号
        // （旧账号保留，便于多账号并存）
        if (first.value.trim() && !manualTyping) {
          const before = list.querySelectorAll('.skey-row').length;
          const add = document.getElementById('skey-add');
          if (add) add.click();
          const all = list.querySelectorAll('.skey-row');
          const val = all.length > before ? all[all.length - 1].querySelector('.skey-val') : null;
          if (val) {
            first = val;
            App.flash('已新增一个账号，可在上方备注区分');
          }
        }
        first.value = json;
        // 账号名填进备注（Trae 的 username 等）：只在该行备注还空着时填，
        // 不覆盖管理员手写的内容。多账号并存时这是区分「哪个是哪个」的唯一线索。
        const row = first.closest('.skey-row');
        const noteEl = row && row.querySelector('.skey-note');
        const name = String(note || '').trim();
        if (noteEl && name && !noteEl.value.trim()) {
          noteEl.value = name;
        }
        // 直接赋值不会触发 input 事件，主动通知账号信息刷新
        first.dispatchEvent(new Event('input', { bubbles: true }));
      },
      onProtocol: meta => {
        // 协议写进本弹窗自己的隐藏字段（不再是「隐藏面板里的可见控件」）
        const pf = document.querySelector('#src-form input[name="protocol"]');
        if (pf) pf.value = meta.id;
        if (typeof SourceAccountInfo !== 'undefined') {
          SourceAccountInfo.refresh();
          // 协议变了，积分路由跟着变（按钮在 mount 时已绑好，这里只换路由）
          if (typeof SourceAccountInfo.setCreditRoute === 'function') {
            SourceAccountInfo.setCreditRoute(
              (route, body) => Api.call(getCtx().apiBase + '?route=' + route, { method: 'POST', body, csrf: true }),
              SourceAccountInfo.defaultCreditRoute(meta.id)
            );
          }
        }
        if (typeof SourceAccountDevice !== 'undefined') {
          // 设备身份按钮显隐随协议变化（不是每家上游都有设备号概念）
          SourceAccountDevice.mount({
            call: (route, body) => Api.call(getCtx().apiBase + '?route=' + route, { method: 'POST', body, csrf: true }),
            sourceId: getCtx().sourceId ? getCtx().sourceId() : 0,
            protocol: meta.id,
          });
        }
        if (typeof SourceAccountBulk !== 'undefined') SourceAccountBulk.setProtocol(meta.id);
        // 名称：只在用户没手填过时按协议名自动带出
        const label = (meta.name || meta.id || '').trim();
        const nf = document.querySelector('#src-form input[name="name"]');
        if (nf && label) {
          const cur = nf.value.trim();
          if (cur === '' || cur === getCtx().autoName()) {
            getCtx().setAutoName(label);
            nf.value = label;
          }
        }
        // base_url 由后端按协议默认值落库；这里只把它同步到隐藏字段，
        // 保证「不手动改也能保存成正确的上游地址」。
        const uf = document.querySelector('#src-form input[name="base_url"]');
        if (uf && meta.url) uf.value = meta.url;
      },
    });
    return true;
  }

  return { mountInline };
})();
