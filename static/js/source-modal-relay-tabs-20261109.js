/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Tab 与主表单接线
   职责：1) 「普通接口 / 反代接口」Tab 切换（首次进入才构建面板）
         2) 把后端登记的协议补进主弹窗的静态协议下拉（新协议免改主弹窗）
         3) 切换协议时同步 protocol 字段与默认上游 URL——只填空值或
            上一个协议自动填的地址，绝不覆盖用户手填的 URL
   依赖：面板由 SourceRelayPanel 提供（html / bind / detach / loadProtocols）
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
    let autoUrl = '';   // 上一个协议自动填入的默认 URL（仅在未被改动时允许替换）
    const showPane = name => {
      document.querySelectorAll('.src-tab').forEach(b => b.classList.toggle('active', b.dataset.pane === name));
      if (paneNormal) paneNormal.style.display = name === 'normal' ? '' : 'none';
      paneRelay.style.display = name === 'relay' ? '' : 'none';
    };
    document.querySelectorAll('.src-tab').forEach(btn => btn.addEventListener('click', () => {
      const name = btn.dataset.pane;
      showPane(name);
      if (name !== 'relay') { api.detach(); return; }
      if (bound) return;
      bound = true;
      paneRelay.innerHTML = api.html();
      api.bind({
        apiBase: c.apiBase,
        srcProtocol,
        // 编辑既有反代源时可回填凭据（普通源的 key 由面板按协议判断后忽略）
        existingKey: c.rows && c.rows[0] ? (c.rows[0].key_value || '') : '',
        onCredential: json => {
          const first = document.querySelector('#skey-list .skey-row .skey-val');
          if (first) first.value = json;
        },
        onProtocol: meta => {
          if (pf) pf.value = meta.id;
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
