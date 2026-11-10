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
   ============================================================ */
'use strict';

const SourceRelayPanel = (() => {
  let protocolMeta = null;   // 当前选中反代协议的元数据
  let ctx = null;            // 主弹窗注入的上下文
  let ops = null;            // RelayOps 实例（WorkBuddy 操作区）
  let protoCache = null;     // 协议清单缓存（打开弹窗预取、打开面板复用）

  const NO_PROTO = `<p class="hint">该协议未登记为反代渠道，按普通源处理：凭据当上游 API Key 用，保存后走普通转发链路。</p>`;
  const NO_QODER = `<p class="hint">Qoder 面板模块未加载，请刷新页面（Ctrl+F5）后重试。</p>`;
  const NO_DEVICE = `<p class="hint">设备码面板模块未加载，请刷新页面（Ctrl+F5）后重试。</p>`;
  const NO_KEY = `<p class="hint">API Key 面板模块未加载，请刷新页面（Ctrl+F5）后重试。</p>`;
  const NO_TRAE = `<p class="hint">Trae 面板模块未加载，请刷新页面（Ctrl+F5）后重试。</p>`;
  // 展示名兜底：正常情况下用 wb_protocols 返回的 name（与 common/relay.php 一致），
  // 仅当后端没给 name 时才用这里，避免下拉出现英文 id。
  const PROTO_NAMES = { 'qwen-code': 'Qwen Code', iflow: 'iFlow', kiro: 'Kiro', 'gemini-cli': 'Gemini CLI' };

  /** 某协议的面板片段：[顶部控件, 操作区]（中间夹共享凭据框，故拆两段） */
  function parts(id) {
    if (id === 'workbuddy') {
      if (typeof RelayWb === 'undefined') {
        console.error('[source-modal-relay] RelayWb 未加载，检查 source-modal-relay-wb*.js');
        return ['<p class="hint">WorkBuddy 面板模块未加载，请刷新页面（Ctrl+F5）后重试。</p>', ''];
      }
      return [RelayWb.topHtml(), RelayWb.opsHtml()];
    }
    if (id === 'qoder') {
      if (typeof RelayQoder === 'undefined') {
        console.error('[source-modal-relay] RelayQoder 未加载，检查 source-modal-relay-qoder*.js');
        return [NO_QODER, ''];
      }
      return [RelayQoder.topHtml(), RelayQoder.opsHtml()];
    }
    // 设备码类协议共用同一主体：qwen-code / kiro（路由名按协议切换）
    if (id === 'qwen-code' || id === 'kiro') {
      if (typeof RelayDevice === 'undefined') {
        console.error('[source-modal-relay] RelayDevice 未加载，检查 source-modal-relay-device*.js');
        return [NO_DEVICE, ''];
      }
      return [RelayDevice.topHtml(), RelayDevice.opsHtml()];
    }
    if (id === 'gemini-cli') {
      if (typeof RelayCreds === 'undefined') {
        console.error('[source-modal-relay] RelayCreds 未加载，检查 source-modal-relay-creds*.js');
        return [NO_KEY, ''];
      }
      return [RelayCreds.topHtml(), RelayCreds.opsHtml()];
    }
    if (id === 'iflow') {
      if (typeof RelayKey === 'undefined') {
        console.error('[source-modal-relay] RelayKey 未加载，检查 source-modal-relay-key*.js');
        return [NO_KEY, ''];
      }
      return [RelayKey.topHtml(), RelayKey.opsHtml()];
    }
    if (id === 'trae') {
      if (typeof RelayTrae === 'undefined') {
        console.error('[source-modal-relay] RelayTrae 未加载，检查 source-modal-relay-trae*.js');
        return [NO_TRAE, ''];
      }
      return [RelayTrae.topHtml(), RelayTrae.opsHtml()];
    }
    return [NO_PROTO, ''];
  }

  /** 逻辑烟测入口：某协议下渲染出的完整面板主体（含两段） */
  const bodyHtml = id => parts(id).join('');

  /** 按当前协议重绘主体，并重新绑定该协议的事件 */
  function renderBody() {
    const id = protocolMeta ? protocolMeta.id : '';
    // 重绘前先停掉上一个主体的定时器（设备码轮询不能跨协议泄漏）
    if (typeof RelayDevice !== 'undefined') RelayDevice.stop();
    const [top, opsHtml] = parts(id);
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
    } else if (id === 'trae' && typeof RelayTrae !== 'undefined') {
      // Trae 需要 apiBase 供 FormData 上传（Api.call 会 JSON.stringify，不适用）
      RelayTrae.bind({ call, currentCred, ctx, setCredential, apiBase: ctx.apiBase });
    }
  }

  /** 登录/查询类调用统一走 apiBase，自动带 CSRF */
  const call = (route, body) => Api.call(ctx.apiBase + '?route=' + route, { method: 'POST', body, csrf: true });

  /** 当前可用的凭据串：优先已登录结果，其次手填内容 */
  const currentCred = () => (document.getElementById('relay-cred')?.value || '').trim();

  /** 设置凭据（同时通知主表单写入密钥框；不回显 token 本身） */
  function setCredential(json, tip) {
    const el = document.getElementById('relay-cred');
    if (el) el.value = json;
    const t = document.getElementById('relay-cred-tip');
    if (t) t.textContent = tip || '凭据已就绪（保存后生效，token 会自动续期）';
    if (ctx.onCredential) ctx.onCredential(json);
  }

  /** 拉协议清单（一次会话只请求一次；失败按空清单降级，不阻塞面板） */
  function loadProtocols(apiBase) {
    if (!protoCache) {
      protoCache = Api.call(apiBase + '?route=wb_protocols', { method: 'GET' })
        .then(r => r.protocols || [])
        .catch(() => []);
    }
    return protoCache;
  }

  /** 面板壳：协议下拉 + 协议主体（上段）+ 共享凭据框 + 操作区（下段） */
  function html() {
    return `
      <div class="relay-pane">
        <label>反代类型</label>
        <select id="relay-protocol"></select>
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
    const list = await loadProtocols(ctx.apiBase);
    list.forEach(p => {
      const o = document.createElement('option');
      o.value = p.id;
      o.textContent = p.name || PROTO_NAMES[p.id] || p.id;
      o.dataset.url = p.default_url || '';
      o.dataset.note = p.note || '';
      sel.appendChild(o);
    });
    const ids = list.map(p => p.id);
    // 编辑既有反代源：优先选中该源自身的协议（qoder 源打开即进 qoder 模式）
    if (ctx.srcProtocol && ids.indexOf(ctx.srcProtocol) !== -1) sel.value = ctx.srcProtocol;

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

  /** 挂载 Tab 切换（主弹窗调用）；具体接线在 SourceRelayTabs */
  function mountTabs(c) {
    if (typeof SourceRelayTabs === 'undefined') {
      console.error('[source-modal-relay] SourceRelayTabs 未加载，检查 source-modal-relay-tabs*.js');
      return;
    }
    SourceRelayTabs.mountTabs({ html, bind, detach, loadProtocols }, c);
  }

  return { html, bind, detach, mountTabs, bodyHtml };
})();
