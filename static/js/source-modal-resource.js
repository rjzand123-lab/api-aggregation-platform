/* ============================================================
   管理后台 · 「普通接口」源编辑弹窗（admin/sources.html 专用）
   职责：只管普通上游源（OpenAI 兼容 / Anthropic Messages）的新增与编辑。
         没有任何反代渠道的概念：不带 Tab、不带凭据 JSON、不带账号/签到，
         也不加载 source-modal-relay-*.js 那一大堆反代面板模块。

   为什么和反代弹窗彻底分开（2026-11-22）：
     原来两页共用 SourceModal，靠 relayOnly / hideRelay 两个开关在**同一套
     逻辑**里分叉。后果是改普通源要小心别弄坏反代面板、改反代要顾及普通源
     的 required 校验（反代页必须把普通面板的控件 disabled 掉才不会静默拦
     保存），两边的概念与副作用互相牵扯。现在：
       source-modal-resource.js  ← 本文件：普通源（含模型/别名/高级选项）
       source-modal-relayentry.js ← 反代渠道：只关心协议/凭据/账号
     各自独立的 DOM、独立的事件、独立提交，互不影响。

   共用部分（都是无状态纯 UI，复用不算耦合）：
     source-modal-models.js     模型列表渲染/获取/测速
     model-capability-ui.js     模型能力字段
     source-modal-account-*     仅反代用，本文件不加载

   依赖：common.js（App.esc/modal/flash/jsonObj）、api.js、admin-common.js、
         source-modal-models.js、model-capability-ui.js

   拆分（2026-11-25）：原文件 351 行，超 200 行硬上限，按职责切成 3 个片段模块，
   本文件只保留 open() 编排，对外接口（SourceModalResource.open）完全不变：
     source-modal-resource-form.js    表单 HTML（keyRowHtml / buildHtml）
     source-modal-resource-models.js  模型状态初始化（build）
     source-modal-resource-submit.js  提交 payload（bind）
   ============================================================ */
'use strict';

const SourceModalResource = (() => {

  /**
   * 打开弹窗
   * @param opts {src, isAdmin(default true), onSaved}
   */
  async function open(opts) {
    const src = opts.src || null;
    const presetProtocol = String(opts.protocol || '').trim();
    const isEdit = !!src;
    const isAdmin = opts.isAdmin !== false;
    const apiBase = isAdmin ? '/api/admin' : '/api/user';
    const onSaved = opts.onSaved;

    // 列表只下发脱敏掩码；编辑弹窗需显示原始密钥，按源 id 单独取一次原文。
    let keyMap = {};
    if (isEdit && src.id) {
      try { keyMap = await App.revealSourceKeys(apiBase, src.id); }
      catch (e) { App.flash(e.message || '读取原始密钥失败', true); return; }
    }
    const rows = (src?.keys && src.keys.length)
      ? src.keys.map(k => Object.assign({}, k, {
          key_value: (k.id && keyMap[String(k.id)] !== undefined) ? keyMap[String(k.id)] : k.key_value,
        }))
      : [{ id: 0, note: '', key_value: '', enabled: true }];
    const rowHtml = rows.map((k, i) => SourceModalResourceForm.keyRowHtml(k, i, isAdmin)).join('');

    // 模型状态（含模块 F 的别名回填）
    const models = SourceModalResourceModels.build(src);

    const close = App.modal(SourceModalResourceForm.buildHtml({ src, isEdit, isAdmin, rowHtml, protocol: presetProtocol, models }), false);
    // 新版布局：左侧分节目录 + 右侧当前节（仅视觉壳，不改字段与绑定）
    if (typeof SourceModalShell !== 'undefined') SourceModalShell.enhance(close.root);

    // ---- 密钥行的增删 ----
    const bindSkeyRow = el => el.querySelector('.skey-del')?.addEventListener('click', () => el.remove());
    document.querySelectorAll('.skey-row').forEach(bindSkeyRow);
    document.getElementById('skey-add').addEventListener('click', () => {
      const list = document.getElementById('skey-list');
      const div = document.createElement('div');
      div.innerHTML = SourceModalResourceForm.keyRowHtml({ note: '', key_value: '', enabled: true }, 0, isAdmin);
      const el = div.firstElementChild;
      list.appendChild(el);
      bindSkeyRow(el);
    });

    // ---- 模型列表（复用无状态渲染模块）----
    const modelPanel = (typeof SourceModels !== 'undefined')
      ? SourceModels.create({ models, apiBase, src, isAdmin, isEdit })
      : { renderModels() {}, mergeFromApi() {}, bind() {} };
    modelPanel.bind();
    modelPanel.renderModels();

    // ---- 密钥行「测试」按钮 ----
    // 普通源走 source_key_test：按行传入该行的 Key 明文，服务端还需源信息
    // 定位 base_url / 协议。collect 把弹窗当前配置一并上传——
    // 未保存的新源（source_id=0）与改过 base_url 的场景都能测。
    if (typeof SourceAccountTest !== 'undefined') {
      const call = (route, body) => Api.call(apiBase + '?route=' + route, {
        method: 'POST', body, csrf: true,
      });
      SourceAccountTest.bind(call, models, {
        route: 'source_key_test',
        sourceId: src ? src.id : 0,
        protocol: src?.protocol || presetProtocol || 'openai',
        collect: () => (typeof SourceModalTestConfig !== 'undefined')
          ? SourceModalTestConfig.collect({ srcId: src ? src.id : 0, models })
          : null,
      });
    }

    // ---- 支付宝设置：独立获取公开模型/厂商目录（不依赖支持模型里已拿到的厂商） ----
    let alipayCatalog = null;
    const savedAlipay = (() => {
      try { return (JSON.parse(src?.alipay_json || '{}').models) || {}; } catch (e) { return {}; }
    })();
    const renderAlipayCatalog = () => {
      const box = document.getElementById('alipay-catalog-box');
      if (!box) return;
      const items = alipayCatalog || [];
      if (!items.length) {
        box.innerHTML = '<p class="fld-hint">点上方按钮拉取支付宝模型与厂商目录，再为每个模型勾选允许使用的厂商。</p>';
        return;
      }
      const modelsHtml = items.map(m => {
        const providers = Array.isArray(m.providers) ? m.providers : [];
        const sel = Array.isArray(savedAlipay[m.id]) ? savedAlipay[m.id] : [];
        return `<div class="alipay-model-item" data-model="${App.esc(m.id)}">
          <div style="margin-bottom:4px;"><b>${App.esc(m.id)}</b></div>
          <div class="alipay-providers" style="display:flex;flex-wrap:wrap;gap:10px;">
            ${providers.map(p => `<label class="fcheck" style="margin:0;"><input type="checkbox" class="alipay-provider-cb" data-model="${App.esc(m.id)}" data-provider="${App.esc(p)}" ${sel.includes(String(p)) ? 'checked' : ''}> ${App.esc(p)}</label>`).join('')}
          </div>
        </div>`;
      }).join('');
      box.innerHTML = modelsHtml || '<p class="fld-hint">支付宝目录为空</p>';
    };
    const loadAlipayCatalog = async () => {
      const btn = document.getElementById('alipay-fetch-catalog');
      const tip = document.getElementById('alipay-catalog-tip');
      if (btn) btn.disabled = true;
      if (tip) tip.textContent = '获取中…';
      try {
        const r = await Api.call(apiBase + '?route=alipay_catalog', { method: 'POST', body: {}, csrf: true });
        alipayCatalog = (Array.isArray(r.items) ? r.items : []).map(it => ({
          id: it.id, name: it.name || it.id,
          providers: Array.isArray(it.providers) ? it.providers : []
        }));
        renderAlipayCatalog();
        if (tip) tip.textContent = '已获取 ' + alipayCatalog.length + ' 个模型';
      } catch (err) {
        if (tip) tip.textContent = '获取失败：' + err.message;
      } finally {
        if (btn) btn.disabled = false;
      }
    };
    const alipayFetchBtn = document.getElementById('alipay-fetch-catalog');
    if (alipayFetchBtn) alipayFetchBtn.addEventListener('click', loadAlipayCatalog);
    const protoSel = document.querySelector('#src-form select[name="protocol"]');
    const protoResolvedAlipay = () => {
      const pv = protoSel ? protoSel.value : (src?.protocol || presetProtocol || 'openai');
      const urlEl = document.querySelector('#src-form input[name="base_url"]');
      const url = (urlEl ? urlEl.value : '') || src?.base_url || '';
      return pv === 'alipay' || (pv === 'openai' && String(url).includes('maas-api.antdigital.com'));
    };
    if (protoResolvedAlipay()) loadAlipayCatalog();
    if (protoSel) protoSel.addEventListener('change', () => { if (protoResolvedAlipay()) loadAlipayCatalog(); });

    // ---- 提交 ----
    SourceModalResourceSubmit.bind({ src, models, apiBase, isAdmin, close, onSaved });
  }

  return { open };
})();
