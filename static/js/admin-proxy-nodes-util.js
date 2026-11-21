/* ============================================================
   管理后台 · 代理节点管理 — 工具函数（测速等）
   ============================================================ */
'use strict';

window.ProxyNodesUtil = {
  getDelayToken: async () => {
    const r = await fetch('/api/public.php?route=get_delay_token');
    if (!r.ok) throw new Error(`Failed to get token: ${r.status}`);
    const data = await r.json();
    if (!data.token) throw new Error('No token in response');
    return data.token;
  },

  testNodeDirect: async (node) => {
    const token = await window.ProxyNodesUtil.getDelayToken();
    const path = `/proxies/${encodeURIComponent(node)}/delay?timeout=5000&url=${encodeURIComponent('http://www.gstatic.com/generate_204')}`;
    // 转发层已从 proxy/ 迁到 api/：proxy/ 目录含节点密码与订阅 token，
    // nginx 已整目录封死，仅此一个对外入口被移到 api/ 下。
    const url = `/api/mihomo-direct.php?token=${token}&path=${encodeURIComponent(path)}`;
    const resp = await fetch(url);
    if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
    const data = await resp.json();
    if (data.delay === undefined) throw new Error('No delay in response');
    return data;
  }
};
