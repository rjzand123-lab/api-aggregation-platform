/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板（协议路由层）
   职责：按后端 relay_protocols() 的登记清单渲染协议下拉；选中协议变化时
         按「协议 → 主体」映射重绘：
           workbuddy  → RelayWb（账号区域/扫码登录/积分/签到/档位实测）
           qoder      → RelayQoder（PAT 登录 + 拉模型目录）
           qwen-code  → RelayDevice（设备码：生成→授权链接→轮询取凭据）
           iflow      → RelayKey（API Key）；gemini-cli → RelayCreds（粘贴凭据 JSON）
         未登记协议降级为「按普通源处理」。同时提供共享凭据框与协议元数据回调。
   凭据：共享凭据框（#relay-cred）各协议都可手填 JSON；保存仍走主表单
         source_save，本面板只负责产出凭据与设定字段。
   依赖：RelayWb / RelayQoder / RelayDevice / RelayKey / RelayCreds、SourceRelayTabs
   文件名说明：改版后改日期后缀（不用 ?v=），规避 12h 静态缓存拿不到新 JS。

   拆分（2026-11-25）：原文件 285 行，超 200 行硬上限，按职责切成 2 个片段模块，
   本文件只保留面板壳与编排，对外接口（html / bind / detach / mountInline /
   bodyHtml）完全不变：
     source-modal-relay-proto.js   协议 → 面板模块映射、片段拼装、协议清单
     source-modal-relay-inline.js  反代专用弹窗的内联挂载（mountInline）
   ============================================================ */
'use strict';

const SourceRelayPanel = (() => {
  let protocolMeta = null;   // 当前选中反代协议的元数据
  let ctx = null;            // 主弹窗注入的上下文
  let ops = null;            // RelayOps 实例（WorkBuddy 操作区）
  let autoName = '';         // mountInline 自动填过的渠道名（用户手改后不再覆盖）

  /** 按当前协议重绘主体，并重新绑定该协议的事件 */
  function renderBody() {
    const id = protocolMeta ? protocolMeta.id : '';
    // 重绘前先停掉上一个主体的定时器（设备码轮询不能跨协议泄漏）
    if (typeof RelayDevice !== 'undefined') RelayDevice.stop();
    const [top, opsHtml] = SourceRelayProto.parts(id);
    document.getElementById('relay-top').innerHTML = top;
    document.getElementById('relay-ops').innerHTML = opsHtml;
    if (id === 'workbuddy' && typeof RelayWb !== 'undefined') RelayWb.bind(ops);
    else if (id === 'qoder' && typeof RelayQoder !== 'undefined') {
      RelayQoder.bind({ call, currentCred, ctx, setCredential });
    } else if ((id === 'qwen-code' || id === 'kiro') && typeof RelayDevice !== 'undefined') {
      // 设备码协议 → 各自的后台路由（新增设备码渠道只需在这张表里加一行）
      const devRoutes = {
        'qwen-code': ['qwencode_device_start', 'qwencode_device_poll'],
        kiro: ['kiro_device_start', 'kiro_device_poll'],
      }[id];
      RelayDevice.bind({ call, setCredential, startRoute: devRoutes[0], pollRoute: devRoutes[1] });
    } else if (id === 'gemini-cli' && typeof RelayCreds !== 'undefined') {
      RelayCreds.bind(Object.assign({ call, setCredential, ctx }, RelayCreds.meta(id)));
    } else if (id === 'iflow' && typeof RelayKey !== 'undefined') {
      RelayKey.bind({ call, setCredential, ctx, probeRoute: 'iflow_probe' });
    } else if (id === 'alipay' && typeof RelayKey !== 'undefined') {
      RelayKey.bind({ call, setCredential, ctx, probeRoute: 'alipay_probe' });
    } else if (id === 'doubao' && typeof window !== 'undefined' && window.RelayDoubao) {
      // 豆包：裸 Cookie 凭据 + 静态模型候选（上游无稳定 /models）
      RelayDoubao.bind(Object.assign({ call, setCredential, ctx }, RelayDoubao.meta()));
    } else if (id === 'trae' && typeof RelayTrae !== 'undefined') {
      // Trae 需要 apiBase 供 FormData 上传（Api.call 会 JSON.stringify，不适用）
      RelayTrae.bind({ call, currentCred, ctx, setCredential, apiBase: ctx.apiBase });
    }
  }

  /** 登录/查询类调用统一走 apiBase，自动带 CSRF */
  const call = (route, body) => Api.call(ctx.apiBase + '?route=' + route, { method: 'POST', body, csrf: true });

  /** 当前可用的凭据串：优先已登录结果，其次手填内容 */
  const currentCred = () => (document.getElementById('relay-cred')?.value || '').trim();

  /** 设置凭据并通知主表单写入密钥框（不回显 token）；note 可选，用于把账号名填入备注 */
  function setCredential(json, tip, note) {
    const el = document.getElementById('relay-cred');
    if (el) el.value = json;
    const t = document.getElementById('relay-cred-tip');
    if (t) t.textContent = tip || '凭据已就绪（保存后生效，token 会自动续期）';
    if (ctx.onCredential) ctx.onCredential(json, note || '');
  }

  /** 面板壳：协议下拉 + 协议主体（上段）+ 共享凭据框 + 操作区（下段） */
  function html() {
    return `
      <div class="relay-pane">
        <div id="relay-proto-row">
          <label>反代类型</label>
          <select id="relay-protocol"></select>
        </div>
        <p class="hint" id="relay-note"></p>
        <div id="relay-top"></div>
        <label>凭据（登录后自动填入；也可手动粘贴 JSON）</label>
        <textarea id="relay-cred" rows="3" placeholder='{"token":"...","refreshToken":"...","uid":"..."}'
          autocomplete="off" spellcheck="false"></textarea>
        <p class="hint" id="relay-cred-tip">未登录。点上方按钮最省事——凭据会自动续期。</p>
        <div id="relay-ops"></div>
      </div>`;
  }

  /** 绑定事件 + 载入协议清单 */
  async function bind(context) {
    ctx = context;
    // 操作区（积分/签到/模型/档位）由独立模块提供，这里只接线
    ops = RelayOps.create({ call, currentCred, ctx, setCredential });
    const cred = document.getElementById('relay-cred');
    cred.addEventListener('input', e => {
      if (ctx.onCredential) ctx.onCredential(e.target.value.trim());
    });

    const sel = document.getElementById('relay-protocol');
    let list = await SourceRelayProto.loadProtocols(ctx.apiBase);
    // 用户端只能选被管理员授权的渠道（后端仍会再校验一次，前端不给出假选项）
    if (typeof window !== 'undefined' && window.__relayUserSide) {
      const allowed = (window.UserSourceRelayCtx && window.UserSourceRelayCtx.protocols) || [];
      list = list.filter(p => allowed.indexOf(p.id) !== -1);
    }
    list.forEach(p => {
      const o = document.createElement('option');
      o.value = p.id;
      o.textContent = p.name || SourceRelayProto.PROTO_NAMES[p.id] || p.id;
      o.dataset.url = p.default_url || '';
      o.dataset.note = p.note || '';
      sel.appendChild(o);
    });
    const ids = list.map(p => p.id);
    // 编辑既有反代源：优先选中该源自身的协议（qoder 源打开即进 qoder 模式）
    if (ctx.srcProtocol && ids.indexOf(ctx.srcProtocol) !== -1) sel.value = ctx.srcProtocol;
    // 两级选择器已选渠道（新增）：直接用该渠道，隐藏重复的协议下拉
    else if (ctx.presetProtocol && ids.indexOf(ctx.presetProtocol) !== -1) {
      sel.value = ctx.presetProtocol;
      const row = document.getElementById('relay-proto-row');
      if (row) row.style.display = 'none';
    }

    const syncMeta = () => {
      const o = sel.selectedOptions[0];
      protocolMeta = o ? { id: o.value, url: o.dataset.url, note: o.dataset.note } : null;
      document.getElementById('relay-note').textContent = protocolMeta ? protocolMeta.note : '';
      if (protocolMeta && ctx.onProtocol) ctx.onProtocol(protocolMeta);
      renderBody();
    };
    sel.addEventListener('change', syncMeta);
    syncMeta();

    // 回填既有凭据（列表接口对管理员已解密）。只对已登记反代协议回填：
    // 普通源的 key 不是凭据 JSON，不能塞进凭据框。
    if (ctx.existingKey && ctx.srcProtocol && ids.indexOf(ctx.srcProtocol) !== -1) {
      cred.value = ctx.existingKey;
      document.getElementById('relay-cred-tip').textContent = '已载入该源现有凭据（未修改则保持原样）';
    }
    return true;
  }

  /** 切走 Tab 时停掉轮询，避免后台空转 */
  function detach() {
    if (ops) ops.stopPoll();
    if (typeof RelayDevice !== 'undefined') RelayDevice.stop();
  }

  /**
   * 内联挂载（反代专用弹窗调用）：见 source-modal-relay-inline.js
   * c 需要提供：apiBase / src / rows / mergeModels / models / isEdit
   */
  function mountInline(c) {
    return SourceModalRelayInline.mountInline(c, {
      html,
      bind,
      getCtx: () => ({
        apiBase: ctx ? ctx.apiBase : '',
        sourceId: ctx ? ctx.sourceId : null,
        autoName: () => autoName,
        setAutoName: v => { autoName = v; },
      }),
    });
  }

  return { html, bind, detach, mountInline, bodyHtml: id => SourceRelayProto.bodyHtml(id) };
})();
