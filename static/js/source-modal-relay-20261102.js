/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板
   职责：WorkBuddy 类反代渠道的全部交互——登录拿凭据、查积分、
         签到、从 API 获取带倍率的模型、实测思考档位。
   产出：凭据 JSON 字符串（写回主表单的密钥框），以及对
         protocol / base_url 的设定；保存仍走主表单的 source_save。
   依赖：window.RelayPanelCtx（由 source-modal.js 注入）
   ============================================================ */
'use strict';

const SourceRelayPanel = (() => {
  let protocolMeta = null;   // 当前选中反代协议的元数据
  let ctx = null;

  const esc = s => App.esc(s === undefined || s === null ? '' : String(s));

  /** 面板 HTML（主弹窗 Tab 切换时注入） */
  function html() {
    return `
      <div class="relay-pane">
        <label>反代类型</label>
        <select id="relay-protocol"></select>
        <p class="hint" id="relay-note"></p>

        <div class="row">
          <div>
            <label>账号区域</label>
            <select id="relay-region">
              <option value="global">国际版（workbuddy.ai）</option>
              <option value="cn">国区（copilot.tencent.com）</option>
            </select>
          </div>
          <div>
            <label>&nbsp;</label>
            <button type="button" class="btn primary" id="relay-login" style="width:100%;">登录获取凭据</button>
          </div>
        </div>

        <div id="relay-login-box" style="display:none;">
          <p class="hint" id="relay-login-tip"></p>
          <p><a id="relay-authurl" href="#" target="_blank" rel="noopener" class="mono" style="word-break:break-all;">点击打开授权链接 →</a></p>
          <p class="hint">在任意浏览器打开上面的链接，扫码或手机号登录；授权完成后本窗口会自动填入凭据。</p>
        </div>

        <label>凭据（登录后自动填入；也可手动粘贴 JSON）</label>
        <textarea id="relay-cred" rows="3" placeholder='{"accessToken":"...","refreshToken":"...","uid":"...","domain":"www.workbuddy.ai"}'></textarea>
        <p class="hint" id="relay-cred-tip">未登录。点上方「登录获取凭据」最省事——凭据会自动续期。</p>

        <div class="row" style="margin-top:10px;">
          <div><button type="button" class="btn ghost" id="relay-credits" style="width:100%;">查询积分</button></div>
          <div><button type="button" class="btn ghost" id="relay-checkin" style="width:100%;">签到</button></div>
        </div>
        <p class="hint" id="relay-bill-tip" style="display:none;"></p>

        <div class="row" style="margin-top:10px;">
          <div><button type="button" class="btn ghost" id="relay-fetch-models" style="width:100%;">获取模型列表（含倍率）</button></div>
          <div><button type="button" class="btn ghost" id="relay-probe" style="width:100%;">实测思考档位</button></div>
        </div>
        <p class="hint" id="relay-probe-tip" style="display:none;"></p>
      </div>`;
  }

  /** 登录/查询类调用统一走 apiBase，自动带 CSRF */
  const call = (route, body) => Api.call(ctx.apiBase + '?route=' + route, { method: 'POST', body, csrf: true });

  /** 当前可用的凭据串：优先已登录结果，其次手填内容 */
  const currentCred = () => (document.getElementById('relay-cred')?.value || '').trim();

  /** 设置凭据（同时通知主表单写入密钥框） */
  function setCredential(json, tip) {
    document.getElementById('relay-cred').value = json;
    const t = document.getElementById('relay-cred-tip');
    t.textContent = tip || '凭据已就绪（保存后生效，token 会自动续期）';
    if (ctx.onCredential) ctx.onCredential(json);
  }

  // 积分/签到/模型/档位操作抽到 source-modal-relay-ops.js（本文件控制在 200 行内）
  let ops = null;

  /** 绑定事件 + 载入协议清单 */
  async function bind(context) {
    ctx = context;
    // 操作区（积分/签到/模型/档位）由独立模块提供，这里只接线
    ops = RelayOps.create({ call, currentCred, ctx, setCredential });
    document.getElementById('relay-login').addEventListener('click', ops.login);
    document.getElementById('relay-credits').addEventListener('click', ops.credits);
    document.getElementById('relay-checkin').addEventListener('click', ops.checkin);
    document.getElementById('relay-fetch-models').addEventListener('click', ops.fetchModels);
    document.getElementById('relay-probe').addEventListener('click', ops.probe);
    document.getElementById('relay-cred').addEventListener('input', e => {
      if (ctx.onCredential) ctx.onCredential(e.target.value.trim());
    });

    // 协议清单由后端 relay_protocols() 提供，新增提供方无需改前端
    const sel = document.getElementById('relay-protocol');
    try {
      const r = await Api.call(ctx.apiBase + '?route=wb_protocols', { method: 'GET' });
      (r.protocols || []).forEach(p => {
        const o = document.createElement('option');
        o.value = p.id; o.textContent = p.name; o.dataset.url = p.default_url || '';
        o.dataset.note = p.note || '';
        sel.appendChild(o);
      });
    } catch (e) { /* 清单取不到时下拉为空，但登录按钮仍可尝试 */ }
    const syncMeta = () => {
      const o = sel.selectedOptions[0];
      protocolMeta = o ? { id: o.value, url: o.dataset.url, note: o.dataset.note } : null;
      document.getElementById('relay-note').textContent = protocolMeta ? protocolMeta.note : '';
      if (protocolMeta && ctx.onProtocol) ctx.onProtocol(protocolMeta);
    };
    sel.addEventListener('change', syncMeta);
    syncMeta();

    // 编辑既有反代源：把已保存的凭据回填（后端列表接口已解密返回给管理员）
    if (ctx.existingKey) {
      document.getElementById('relay-cred').value = ctx.existingKey;
      document.getElementById('relay-cred-tip').textContent = '已载入该源现有凭据（未修改则保持原样）';
    }
    return true;
  }

  /** 切走 Tab 时停掉轮询，避免后台空转 */
  function detach() { if (ops) ops.stopPoll(); }

  /**
   * 挂载「普通接口 / 反代接口」Tab 切换（主弹窗调用）。
   *
   * 反代面板只是「帮用户产出凭据 + 设定 protocol/base_url」的辅助层，
   * 保存仍走主表单的 source_save，所以这里不需要第二套保存逻辑。
   *
   * @param {object} c { models, apiBase, src, rows, renderModels }
   */
  function mountTabs(c) {
    const paneNormal = document.getElementById('pane-normal');
    const paneRelay = document.getElementById('pane-relay');
    if (!paneRelay) return;
    let bound = false;
    const showPane = name => {
      document.querySelectorAll('.src-tab').forEach(b => b.classList.toggle('active', b.dataset.pane === name));
      if (paneNormal) paneNormal.style.display = name === 'normal' ? '' : 'none';
      paneRelay.style.display = name === 'relay' ? '' : 'none';
    };
    document.querySelectorAll('.src-tab').forEach(btn => btn.addEventListener('click', () => {
      const name = btn.dataset.pane;
      showPane(name);
      if (name !== 'relay') { detach(); return; }
      if (bound) return;
      bound = true;
      paneRelay.innerHTML = html();
      bind({
        apiBase: c.apiBase,
        // 编辑既有反代源时回填凭据（列表接口已解密给管理员）
        existingKey: c.src && c.src.protocol === 'workbuddy' && c.rows[0] ? (c.rows[0].key_value || '') : '',
        onCredential: json => {
          const first = document.querySelector('#skey-list .skey-row .skey-val');
          if (first) first.value = json;
        },
        onProtocol: meta => {
          const pf = document.querySelector('select[name="protocol"]');
          const uf = document.querySelector('input[name="base_url"]');
          if (pf) pf.value = meta.id;
          if (uf && !uf.value.trim()) uf.value = meta.url || '';
        },
        // 复用模型子模块的合并逻辑（保留已有勾选、写入倍率）
        onModels: list => { if (c.mergeModels) c.mergeModels(list); },
        firstEnabledModel: () => (c.models.find(m => m.on) || {}).id || '',
      });
    }));
  }

  return { html, bind, detach, mountTabs };
})();
