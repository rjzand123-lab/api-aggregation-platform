/* ============================================================
   管理端 / 用户端 · 新增源「类型 → 反代渠道」两级选择器（2026-12-23）
   职责：先选「正常接口 / 反代渠道」；选反代后展开渠道清单（Trae /
         WorkBuddy / Qoder / 豆包 等，来自后端 wb_protocols 或授权清单），
         选定渠道再打开该渠道自己的编辑弹窗。
   为什么独立文件：管理端与用户端必须同一条两级语义，写两份会分叉。
   依赖：App.modal/App.esc，Api.call（可选，用于拉协议清单）。
   ============================================================ */
'use strict';

const SourceModalTwoStep = (() => {
  const T = App.esc;
  const KNOWN_NAMES = {
    trae: 'Trae', workbuddy: 'WorkBuddy', qoder: 'Qoder', doubao: '豆包', alipay: '支付宝 MaaS'
  };
  const KNOWN_NOTES = {
    trae: '字节 Trae 客户端通道，支持扫码/凭据解析、积分、签到、模型与档位',
    workbuddy: '腾讯 WorkBuddy / CodeBuddy 通道，支持扫码登录、积分、签到与自动化',
    qoder: '阿里 Qoder 通道，支持 PAT 登录、模型目录、额度与每日奖励',
    doubao: '豆包网页版 Cookie 通道（文本对话）',
    alipay: '支付宝 MaaS 官方 API（OpenAI 兼容，支持指定模型厂商）'
  };

  /** 规范化渠道清单：只保留有 id 的项，补中文名与说明 */
  function normalize(list) {
    return (Array.isArray(list) ? list : [])
      .filter(p => p && p.id)
      .map(p => ({
        id: String(p.id),
        name: String(p.name || KNOWN_NAMES[p.id] || p.id),
        note: String(p.note || KNOWN_NOTES[p.id] || ''),
      }));
  }

  /** 打开两级选择层：opts.title/relayProtocols/onNormal/onRelayChannel */
  function open(opts) {
    const o = opts || {};
    let kind = 'normal';       // normal | relay
    let channel = '';          // 第二级选中的渠道
    let channels = normalize(o.relayProtocols);

    const html = `
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>${T(o.title || '新增源')}</h3>
        <div class="modal-sub">先选类型；反代渠道再选具体渠道。选定后进入该渠道自己的表单与设置。</div>
        <div class="src-tabs" role="tablist" style="margin:14px 0 10px;">
          <button type="button" class="src-tab is-on" role="tab" aria-selected="true" data-kind="normal">
            正常接口<span class="src-tab-n">OpenAI / Anthropic</span>
          </button>
          <button type="button" class="src-tab" role="tab" aria-selected="false" data-kind="relay">
            反代渠道<span class="src-tab-n">Trae / WorkBuddy / Qoder</span>
          </button>
        </div>
        <div id="ts-step"></div>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="ts-go">下一步</button>
        </div>
      </div>`;
    const close = App.modal(html, false);
    const step = document.getElementById('ts-step');
    const go = document.getElementById('ts-go');

    function renderStep() {
      if (kind === 'normal') {
        step.innerHTML = `<p class="hint" style="line-height:1.8;">填写上游 URL 与 API Key，可选 OpenAI 兼容或 Anthropic Messages 协议。</p>`;
        go.textContent = '下一步';
        go.disabled = false;
        return;
      }
      if (!channels.length) {
        step.innerHTML = `<p class="hint">正在读取可用反代渠道…</p>`;
        go.textContent = '下一步';
        go.disabled = true;
        loadChannels().then(list => { channels = list; renderStep(); });
        return;
      }
      step.innerHTML = `<label style="display:block;margin-bottom:6px;">选择反代渠道</label>`
        + `<div id="ts-channels" role="radiogroup" style="display:grid;gap:8px;">`
        + channels.map(c => `
            <label class="relay-channel-opt" data-ch="${T(c.id)}"
              style="display:flex;gap:10px;align-items:flex-start;padding:10px 12px;border:1px solid color-mix(in srgb,var(--ink) 16%,transparent);border-radius:10px;cursor:pointer;">
              <input type="radio" name="ts-channel" value="${T(c.id)}" ${channel === c.id ? 'checked' : ''}>
              <span><b>${T(c.name)}</b><br><span class="hint">${T(c.note)}</span></span>
            </label>`).join('')
        + `</div>`;
      step.querySelectorAll('input[name="ts-channel"]').forEach(r => r.addEventListener('change', () => {
        channel = r.value;
        go.disabled = !channel;
      }));
      go.disabled = !channel;
    }

    function loadChannels() {
      if (typeof o.loadProtocols === 'function') return Promise.resolve(o.loadProtocols()).then(normalize);
      return Api.call('/api/admin?route=wb_protocols', { method: 'GET' })
        .then(r => normalize(r.protocols || []))
        .catch(() => []);
    }

    document.querySelectorAll('[data-kind]').forEach(btn => btn.addEventListener('click', () => {
      kind = btn.dataset.kind;
      document.querySelectorAll('[data-kind]').forEach(b => {
        const on = b === btn;
        b.classList.toggle('is-on', on);
        b.setAttribute('aria-selected', String(on));
      });
      renderStep();
    }));
    go.addEventListener('click', () => {
      if (kind === 'normal') { close(); if (o.onNormal) o.onNormal(); return; }
      if (!channel) { App.flash('请选择一个反代渠道', true); return; }
      close();
      if (o.onRelayChannel) o.onRelayChannel(channel);
    });
    renderStep();
  }

  return { open, normalize };
})();
