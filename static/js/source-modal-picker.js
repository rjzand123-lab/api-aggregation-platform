/* ============================================================
   管理后台 · 新增/编辑源 · 类型选择器（source-modal-picker.js）

   2026-12-07 渠道合并时新增。需求原话：

     「添加反代渠道是怎么样呢？点击新增按钮之后，通过 TAB 标签进行切换。」

   所以「＋ 新增」不再直接开某一种弹窗，而是先给一个**类型选择层**：
   顶部两个 TAB（普通接口 / 反代渠道），选哪个就渲染哪一套表单。
   选中后立即交给既有弹窗模块（SourceModalResource / SourceModalRelayEntry），
   本文件不重复实现任何表单字段——两套弹窗的字段与提交逻辑各自独立且已经
   稳定，重写一遍只会引入两处口径漂移。

   ## 编辑已有源时 TAB 锁定

   需求方选择：「自动选中该源类型并锁定（灰掉不可切换）」。
   理由：普通源与反代源的字段差异极大（反代要凭据 JSON、账号、签到，
   普通源要 base_url/限流码），互相转换等于把两套数据模型硬拼在一起，
   转换过程中必然丢字段。要换类型就删了重建，语义清楚。

   依赖：common.js（App.modal/App.esc）、api.js、admin-common.js、
         source-modal-resource.js（普通源弹窗）、source-modal-relayentry.js（反代弹窗）
   ============================================================ */
'use strict';

const SourceModalPicker = (() => {
  const T = App.esc;

  /** 打开选择层：编辑直接开对应弹窗；新增先出「正常/反代 → 渠道」两级选择 */
  function open(opts) {
    const src = opts.src || null;
    // 编辑：按类型直接开，不弹选择层（多一次点击没有信息量）
    if (src) {
      if (src.is_relay) {
        if (typeof SourceModalRelayEntry === 'undefined') {
          App.flash('反代渠道弹窗未加载，请刷新页面（Ctrl+F5）后重试', true);
          return;
        }
        SourceModalRelayEntry.open({ src, onSaved: opts.onSaved });
      } else {
        SourceModalResource.open({ src, isAdmin: opts.isAdmin !== false, onSaved: opts.onSaved });
      }
      return;
    }
    // 新增：两级选择（正常接口/反代渠道 → 具体渠道）
    openChooser(opts);
  }

  /** 选择层：两个 TAB + 说明，选中即打开对应弹窗 */
  function openChooser(opts) {
    // 2026-12-23：统一到共享两级选择器（正常/反代 → 渠道），用户端复用同一份。
    if (typeof SourceModalTwoStep !== 'undefined') {
      SourceModalTwoStep.open({
        title: '新增源',
        onNormal: protocol => SourceModalResource.open({ src: null, isAdmin: opts.isAdmin !== false, onSaved: opts.onSaved, protocol }),
        onRelayChannel: id => {
          if (typeof SourceModalRelayEntry === 'undefined') {
            App.flash('反代渠道弹窗未加载，请刷新页面（Ctrl+F5）后重试', true);
            return;
          }
          SourceModalRelayEntry.open({ src: null, protocol: id, onSaved: opts.onSaved });
        },
      });
      return;
    }
    const html = `
      <div class="modal" style="max-width:520px;">
        <button class="modal-close" data-close>×</button>
        <h3>新增源</h3>
        <div class="modal-sub">先选类型，再填对应的表单。两种类型的字段完全不同，保存后不可互相转换。</div>
        <div class="src-tabs" role="tablist" style="margin:14px 0;">
          <button type="button" class="src-tab is-on" role="tab" aria-selected="true" data-kind="normal">
            普通接口<span class="src-tab-n">OpenAI / Anthropic</span>
          </button>
          <button type="button" class="src-tab" role="tab" aria-selected="false" data-kind="relay">
            反代渠道<span class="src-tab-n">Trae / WorkBuddy 等</span>
          </button>
        </div>
        <div id="picker-desc" class="muted" style="font-size:12.5px;line-height:1.8;min-height:52px;"></div>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="picker-go">下一步</button>
        </div>
      </div>`;

    const DESC = {
      normal: '普通上游接口：填上游 URL 与 API Key，可选 OpenAI 兼容或 Anthropic Messages 协议。'
        + '同一个源可配多个密钥做主备。',
      relay: '反代渠道：借用官方客户端的登录态转发（Trae / WorkBuddy / Qoder 等）。'
        + '需要先选协议，再登录或上传凭据；每个渠道可挂多个账号，各自签到与积分。',
    };
    let kind = 'normal';

    const close = App.modal(html, false);
    const desc = document.getElementById('picker-desc');
    desc.textContent = DESC[kind];

    document.querySelectorAll('[data-kind]').forEach(btn => btn.addEventListener('click', () => {
      kind = btn.dataset.kind;
      document.querySelectorAll('[data-kind]').forEach(b => {
        const on = b === btn;
        b.classList.toggle('is-on', on);
        b.setAttribute('aria-selected', String(on));
      });
      desc.textContent = DESC[kind];
    }));

    document.getElementById('picker-go').addEventListener('click', () => {
      close();
      if (kind === 'relay') {
        if (typeof SourceModalRelayEntry === 'undefined') {
          App.flash('反代渠道弹窗未加载，请刷新页面（Ctrl+F5）后重试', true);
          return;
        }
        SourceModalRelayEntry.open({ src: null, onSaved: opts.onSaved });
      } else {
        SourceModalResource.open({ src: null, isAdmin: opts.isAdmin !== false, onSaved: opts.onSaved });
      }
    });
  }

  return { open };
})();
