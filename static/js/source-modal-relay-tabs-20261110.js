/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Tab 与主表单接线
    职责：1) 「普通接口 / 反代接口」Tab 切换（首次进入才构建面板）
          2) 把后端登记的协议补进主弹窗的静态协议下拉（新协议免改主弹窗）
          3) 切换协议时同步 protocol 字段与默认上游 URL——只填空值或
             上一个协议自动填的地址，绝不覆盖用户手填的 URL
          4) 反代页自动带出「名称」（用户不必切回普通页填名），并临时禁用
             隐藏面板里的表单控件，避免原生 required 校验静默拦截保存
    依赖：面板由 SourceRelayPanel 提供（html / bind / detach / loadProtocols）
    文件名说明：改版后改日期后缀（不用 ?v=），规避 12h 静态缓存拿不到新 JS。
    ============================================================ */
'use strict';

const SourceRelayTabs = (() => {

  /**
   * @param {object} api { html, bind, detach, loadProtocols }
   * @param {object} c   { models, apiBase, src, rows, mergeModels }
   */
  function mountTabs(api, c) {
    const paneNormal = document.getElementById('pane-normal');
    const paneRelay = document.getElementById('pane-relay');
    if (!paneRelay) return;
    const srcProtocol = (c.src && c.src.protocol) || '';
    const pf = document.querySelector('select[name="protocol"]');
    let autoName = '';   // 本模块自动填过的名称（用户手改后不再覆盖）

    // 编辑既有源：先给源的 protocol 补占位项，保证「不点反代面板直接保存」
    // 也不会把 protocol 写错；显示名随后按后端登记清单补全。
    if (pf && srcProtocol && !Array.from(pf.options).some(o => o.value === srcProtocol)) {
      const o = document.createElement('option');
      o.value = srcProtocol; o.textContent = srcProtocol;
      pf.appendChild(o);
      pf.value = srcProtocol;
    }
    api.loadProtocols(c.apiBase).then(list => {
      if (!pf) return;
      list.forEach(p => {
        const hit = Array.from(pf.options).find(x => x.value === p.id);
        if (hit) { hit.textContent = p.name; return; }
        const o = document.createElement('option');
        o.value = p.id; o.textContent = p.name;
        pf.appendChild(o);
      });
    });

    let bound = false;
    let manualTyping = false; // 正在「凭据」文本框里手动输入（此时不追加账号行）
    let autoUrl = '';   // 上一个协议自动填入的默认 URL（仅在未被改动时允许替换）
    const showPane = name => {
      document.querySelectorAll('.src-tab').forEach(b => b.classList.toggle('active', b.dataset.pane === name));
      const relay = name === 'relay';
      if (paneNormal) {
        paneNormal.style.display = relay ? 'none' : '';
        // 【保存静默失败的修复】隐藏面板里的 name / base_url 带 required：
        // 控件 display:none 后浏览器无法聚焦提示，原生校验直接拦下 submit，
        // 连 submit 事件都不触发——表现为「授权成功后点保存没反应」。
        // disabled 元素既不参与原生校验也不随原生表单提交，但 DOM 属性
        // （value / checked）仍可读，本弹窗手工组装 body 的链路不受影响。
        // 只禁用 input/select/textarea，不动 #skey-add 等按钮。
        paneNormal.querySelectorAll('input, select, textarea').forEach(el => { el.disabled = relay; });
      }
      paneRelay.style.display = relay ? '' : 'none';
    };
    document.querySelectorAll('.src-tab').forEach(btn => btn.addEventListener('click', () => {
      const name = btn.dataset.pane;
      showPane(name);
      if (name !== 'relay') { api.detach(); return; }
      if (bound) return;
      bound = true;
      paneRelay.innerHTML = api.html();
      // 区分「登录/扫码拿到新凭据」与「在凭据框里手动输入」：后者每敲一键都会回调，
      // 若一律追加会刷出一堆账号行。捕获阶段打标，输入事件结束即复位。
      paneRelay.addEventListener('input', ev => {
        if (ev.target && ev.target.id === 'relay-cred') {
          manualTyping = true;
          setTimeout(() => { manualTyping = false; }, 0);
        }
      }, true);
      api.bind({
        apiBase: c.apiBase,
        srcProtocol,
        // 编辑既有反代源时可回填凭据（普通源的 key 由面板按协议判断后忽略）
        existingKey: c.rows && c.rows[0] ? (c.rows[0].key_value || '') : '',
        onCredential: json => {
          const list = document.getElementById('skey-list');
          let first = list && list.querySelector('.skey-row .skey-val');
          if (!first) return;
          // 第一行已有值且这次是登录/扫码拿到的新凭据 → 追加一行账号（复用主弹窗
          // 「添加密钥」按钮，删除事件已由主弹窗绑定），旧账号保留以便多账号并存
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
        },
        onProtocol: meta => {
          if (pf) pf.value = meta.id;
          // 反代页默认不显示「名称」输入框（在隐藏的普通页里），用户很容易漏填导致
          // 后端 400「名称不能为空」。用协议展示名自动带出；用户手改后不再覆盖。
          const label = (pf && pf.selectedOptions[0] ? pf.selectedOptions[0].textContent : meta.id).trim();
          const nf = document.querySelector('input[name="name"]');
          if (nf) {
            const cur = nf.value.trim();
            if ((cur === '' || cur === autoName) && label) {
              autoName = label;
              nf.value = autoName;
            }
          }
          const uf = document.querySelector('input[name="base_url"]');
          if (!uf) return;
          const cur = uf.value.trim();
          // 默认 URL 只在「为空」或「还是上一个协议自动填的地址」时覆盖
          if (!cur || cur === autoUrl) {
            uf.value = meta.url || '';
            autoUrl = (meta.url || '').trim();
          }
        },
        // 复用模型子模块的合并逻辑（保留已有勾选、写入倍率）
        onModels: list => { if (c.mergeModels) c.mergeModels(list); },
        firstEnabledModel: () => (c.models.find(m => m.on) || {}).id || '',
      });
    }));
  }

  return { mountTabs };
})();
