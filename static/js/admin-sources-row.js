/* ============================================================
   管理后台 · API源 · 单行渲染（admin-sources-row.js）

   从 admin-sources.js 拆出（2026-12-04）：原文件加完等级 TAB 与排序后
   230 行，超 200 目标线。查重无重复，按**职责**拆：
     · 本文件：一行源长什么样（纯函数，无状态、无请求）
     · admin-sources.js：什么时候加载、点了之后调哪个接口

   ## 2026-12-07：反代渠道并入本表

   需求原话：「把反代的那几条渠道合并进 API源列表，反代渠道那一个页面
   就可以移除掉了」。所以这里不再按 is_relay 过滤掉反代源，而是在同一张表里
   用「协议」列区分：普通源显示 openai/anthropic，反代源显示协议展示名。

   ## 2026-12-07 补充：账号与积分回到主表

   需求原话：「返代账号或者渠道，它就看着比单独的返代渠道页面里面的东西
   少了很多……最主要的积分你总得显示出来吧，然后还有之前在返代渠道页面的
   那几个对渠道相关的功能」。

   所以主表加了「账号」「积分」两列，内容直接复用原反代页的
   RelayAccRender.accountCell / creditCell——同一份投影、同一套渲染，
   不另写一遍（积分口径与「用完倒计时」的算法只该有一处实现）。

   普通源没有账号概念，这两格显示「—」，列宽固定不跳动。

   依赖：common.js（App.esc / App.arr / App.jsonObj / App.effortOpts）、
         admin-common.js（tierBadge）、
         admin-relay-accounts-render.js（RelayAccRender，可选）。
         须在 admin-sources.js 之前加载。
   ============================================================ */
'use strict';

window.AdminSourcesRow = (() => {
  const T = App.esc;
  const { tierBadge } = AdminCommon;
  const DASH = '<span class="muted">—</span>';

  /**
   * 可展开格：默认单行省略，点一下就地展开（绑定见 admin-sources-actions.js）
   *
   * 为什么不用全局 .cell-fold：那个类在 admin-layout-forms.css 里写死
   * height:28px / max-width:190px，不随字号变；本页要求宽高都跟着 --fs-1 缩放，
   * 改全局会影响其它页面，所以本页单独用 .src-fold + .src-clamp。
   */
  const foldCell = (cls, inner, title) =>
    '<td class="' + cls + ' src-fold" tabindex="0" aria-expanded="false"'
    + ' title="' + T(title) + '">' + inner + '</td>';

  /** 单行：普通源与反代源共用同一套列，差异只在「协议 / 账号 / 积分」三格 */
  function rowHtml(s) {
    let models = [];
    try { models = JSON.parse(s.models || '[]'); } catch (e) {}
    const keyN = (s.keys || []).filter(k => k.enabled).length;
    const visN = App.arr(s.vision_models).length;
    // 模块 F：别名表 {源内模型名: 对外别名}，用于在模型列标注「真名 → 别名」
    const aliases = App.jsonObj(s.model_aliases);
    // 模型后缀显示思考档位（来自 model_meta.effort_json），如 DeepSeek-V4-Flash[high/extra_high]
    const meta = (s && typeof s.model_meta === 'object') ? s.model_meta : {};
    const modelStr = models.map(id => {
      const eff = App.effortOpts(meta[id] && meta[id].effort_json);
      const base = eff.length ? id + '[' + eff.join('/') + ']' : id;
      const al = aliases[id];
      return al ? base + ' ⇄ ' + al : base;
    }).join(', ') + (visN ? ' 🖼' + visN : '');

    const isRelay = !!s.is_relay;
    // 协议格：反代源显示协议展示名 + 徽标；普通源保留 Anthropic 标记
    const proto = isRelay
      ? '<span class="badge sm mid">' + T(s.relay_name || s.protocol) + '</span>'
      : (s.protocol === 'anthropic' ? ' <span class="badge sm mid">Anthropic</span>' : '');

    // 账号 / 积分：反代源走 RelayAccRender（与旧反代页逐字一致），普通源显示「—」。
    // 两列宽度一致：普通源与反代源混排时，一列有内容一列是「—」，
    // 宽度不同会让整行左右跳。
    const hasAccRender = typeof RelayAccRender !== 'undefined';
    const accCell = (isRelay && hasAccRender)
      ? foldCell('col-acc src-acc-toggle',
        '<span class="src-clamp src-acc-list">' + RelayAccRender.accountCell(s) + '</span>',
        '点击展开账号浮层：长别名与积分分两栏显示')
      : '<td class="col-acc">' + DASH + '</td>';
    const creditCell = (isRelay && hasAccRender)
      ? foldCell('col-credit',
        '<span class="src-clamp">' + RelayAccRender.creditCell(s) + '</span>',
        '点击展开/收起积分与签到状态')
      : '<td class="col-credit">' + DASH + '</td>';

    // 明细行开关：独立按钮，不再靠点账号/积分/模型格——
    // 那三格现在各自负责展开自己的溢出内容，若同时开关明细行，
    // 点一下会同时发生两件事，且明细行里的签到按钮容易被误触。
    const detailBtn = (isRelay && typeof AdminSourcesDetail !== 'undefined')
      ? '<button type="button" class="btn sm ghost" data-detail-toggle="1"'
        + ' title="展开/收起账号签到与模型明细">明细</button>'
      : '';
    const opsSum = '<div class="ops-sum">'
      + '<button class="btn sm ghost" data-act="edit" data-id="' + s.id + '">编辑</button>'
      + detailBtn
      + '<button type="button" class="btn sm ghost" data-ops-toggle="1" title="展开全部操作">更多</button>'
      + '</div>';
    // 默认只露「编辑 / 明细 / 更多」三个，其余收进展开态。
    // 展开是管理员主动点的，此时该格变高符合预期；默认所有主行等高。
    const opsFull = '<div class="ops-full">'
      + '<button class="btn sm ghost" data-act="clone" data-id="' + s.id + '" title="复制为「(副本)」并停用，用于同平台多 Key 主备">克隆</button>'
      + '<button class="btn sm ghost" data-act="test" data-id="' + s.id + '">测试</button>'
      + '<button class="btn sm ghost" data-act="health" data-id="' + s.id + '" title="只读检查冷却原因与剩余时间">检查</button>'
      + ((s.balance_url || '').trim() ? '<button class="btn sm ghost" data-act="balance" data-id="' + s.id + '">查余额</button>' : '<span class="btn sm ghost" style="opacity:.3;">—</span>')
      + ((s.protocol === 'workbuddy' || s.protocol === 'trae')
        ? '<button class="btn sm ghost" data-act="refresh-all" data-id="' + s.id + '" title="用 refreshToken 为所有账号续期并补全账号名">一键续期</button>'
        : '')
      + '<button class="btn sm danger" data-act="delete" data-id="' + s.id + '">删除</button>'
      + '<button type="button" class="btn sm ghost" data-ops-close="1">收起</button>'
      + '</div>';

    // 列宽由 admin-sources.js 的 <colgroup> 决定（与这里 class 一一对应）。
    // 少写一个类名不会报错，只会让那格失去自己的宽度比例。
    return `
      <tr>
        <td class="col-priority">${+s.priority}</td>
        <td class="col-name src-fold" tabindex="0" aria-expanded="false" title="点击展开/收起完整名称">
          <span class="src-clamp"><b>${T(s.name)}</b>${proto}</span></td>
        <td class="col-tier">${tierBadge(+s.tier)}</td>
        ${accCell}
        ${creditCell}
        ${foldCell('col-url', '<span class="src-clamp mono">' + T(s.base_url) + '</span>', '点击展开/收起完整URL')}
        <td class="col-keys"><span class="badge on">${keyN} 个密钥</span></td>
        ${foldCell('col-models', '<span class="src-clamp mono">' + T(modelStr) + '</span>', '点击展开/收起完整模型列表')}
        ${ratioCell(s)}
        ${foldCell('col-cum', '<span class="src-clamp">总' + (+s.request_count)
          + ' <span class="muted">· 成' + (+s.success_count) + ' · 败' + (+s.fail_count) + '</span></span>',
          '点击展开/收起完整累计')}
        <td class="col-status"><span class="badge ${+s.status ? 'on' : 'off'} src-status" data-id="${s.id}" style="cursor:pointer;" title="点击切换启用/停用">${+s.status ? '启用' : '停用'}</span></td>
        <td class="col-ops">${opsSum}${opsFull}</td>
      </tr>` + detailRow(s);
  }

  /**
   * 预算量尺：实测字符/token 与配置值对照（2026-12-09）
   *
   * 为什么需要这一格：token_chars_ratio 决定「多少字符折成 1 个 token」，
   * 是上下文裁剪的量尺。它配错时**没有任何报错**——只是悄悄把用户的
   * 历史裁掉。源 66 曾长期配 1.35 而实测 3.00，等于把 token 数放大 2.2 倍，
   * 10 万字符的请求就被判定超预算、砍掉上百条历史，而界面上一个数都看不到。
   *
   * 判据：偏差 >20% 标黄（与后端自动校准的写入阈值 ratioMinChange 同口径，
   * 免得「界面标黄但自动校准不动」或反过来）。样本不足时明说「样本不足」，
   * 不给假数字——那比不显示更糟。
   */
  function ratioCell(s) {
    const cfg = (s.token_chars_ratio === null || s.token_chars_ratio === undefined)
      ? null : +s.token_chars_ratio;
    const real = (s.ratio_measured === null || s.ratio_measured === undefined)
      ? null : +s.ratio_measured;
    const fmt = v => (Math.round(v * 100) / 100).toString();
    if (cfg === null && real === null) {
      return foldCell('col-ratio', '<span class="src-clamp muted" title="未配置换算系数，按字符构成估算；该源也还没有足够的成功请求可供实测">自动</span>', '点击展开/收起完整预算量尺说明');
    }
    if (real === null) {
      return foldCell('col-ratio', '<span class="src-clamp"><span class="mono">' + (cfg === null ? '自动' : fmt(cfg)) + '</span>'
        + ' <span class="muted" title="该源近 14 天成功请求不足 20 条，无法算出可信的实测值">样本不足</span></span>',
        '点击展开/收起完整预算量尺说明');
    }
    const shown = cfg === null ? '自动' : fmt(cfg);
    const dev = cfg === null ? 0 : Math.abs(real - cfg) / cfg;
    const bad = cfg !== null && dev > 0.2;
    const tip = '实测 ' + fmt(real) + ' 字符/token；配置 ' + (cfg === null ? '自动估算' : fmt(cfg))
      + (bad
        ? '。偏差 ' + Math.round(dev * 100) + '%：裁剪判定按配置值估算，配置偏小会把 token 放大，导致请求被过早裁剪。'
        : '。偏差在 20% 以内，裁剪判定可信。');
    return foldCell('col-ratio',
      '<span class="src-clamp"><span class="mono">' + shown + '</span>'
      + (bad
        ? ' <span class="badge" style="background:#b45309;color:#fff;">实测 ' + fmt(real) + '</span>'
        : ' <span class="muted">≈' + fmt(real) + '</span>')
      + '</span>', tip);
  }

  /**
   * 反代源的折叠明细行（默认隐藏）
   *
   * 内容由 AdminSourcesDetail 提供（签到计划 / 一键签到 / 模型块），
   * 普通源返回空串——没有第二张表就不该多渲染一个空 tr，
   * 否则表格会出现看不见的空行（colspan 撑高）。
   */
  function detailRow(s) {
    if (!s.is_relay || typeof AdminSourcesDetail === 'undefined') return '';
    const body = AdminSourcesDetail.body(s);
    if (!body) return '';
    // data-models 挂该源已勾选的模型：账号块的「测试」按钮从这里随机挑一个
    const mrows = Array.isArray(s.model_rows) ? s.model_rows : [];
    const picked = mrows.filter(m => m && m.id).map(m => ({ id: m.id }));
    return '<tr data-detail="1" data-models="' + T(JSON.stringify(picked)) + '"'
      + ' style="display:none;"><td colspan="12" style="padding:8px 14px;">'
      + body + '</td></tr>';
  }

  return { rowHtml: rowHtml };
})();
