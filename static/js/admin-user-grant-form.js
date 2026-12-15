/* ============================================================
   管理后台 · 用户 · 「额外额度」弹窗表单构建（多批次版）

   2026-11-25 改造：一个用户可以有多份额度，每份独立到期。
   场景：「送 7 天额度，用了剩 200，又发一份新的」
        → 旧的 200 在自己的到期日作废，新份不受影响。

   弹窗结构：
     ① 汇总条：共几份、合计还剩多少、哪份最先到期
     ② 批次列表：每份一行，带自己的状态徽标与「清零/收回」按钮
     ③ 新增一份：类型（赠送/付费）+ 档位 + token 额度 + 扣费模式 + 有效期 + 备注
     ④ 密钥消耗明细

   设计约束：
     - 档位勾选列出全部四档；本来就能用的档标注「本来就有」但仍可勾选
       （额度包是 token 池，勾选表示这份包的额度抵扣这一档，不是只授权限）
     - 编辑某一批不覆盖已用量（后端保证），因此每行有独立的「清零」按钮
     - 所有状态文案由后端 status_name 给出，前端不自己判过期/用尽
     - 保存/新增都传 batch_id 或走 add 路由，不存在「覆盖整份」的入口

   2026-12-03 两次拆分（原文件 286 行超 240 死线）：
     · 批次列表渲染 → admin-user-grant-batches.js
     · 档位复选框 / 类型下拉 → admin-user-grant-util.js
   本文件只剩「弹窗骨架 + 新增表单 + 编辑表单」，并新增 kind 下拉。

   依赖：key-tiers.js（KeyTiers）、admin-user-grant-util.js、
         admin-user-grant-batches.js（均须先于本文件加载）
   ============================================================ */
'use strict';

window.AdminUserGrantForm = (() => {
  const { T, num, tierBoxes, kindOptions, versionOptions } = window.AdminUserGrantUtil;
  const Batches = window.AdminUserGrantBatches;

  /** 「新增一份」表单（多批次后这是主入口） */
  function addForm(d) {
    const baseMask = +d.base_mask || 0;
    const modes = d.deduct_modes || [];
    const curMode = +d.default_deduct_mode;
    const modeOpts = modes.map(m =>
      '<option value="' + (+m.v) + '"' + (+m.v === curMode ? ' selected' : '') + '>'
      + T(m.name) + '</option>').join('');
    return '<div class="usec" style="border-top:1px dashed rgba(255,255,255,.12);padding-top:12px;">'
      + '<label style="margin-top:0;">新增一份额度'
      + '<span class="fld-tip">旧的批次完全不受影响，各自到期</span></label>'
      + '<div id="ugrant-add-tiers">' + tierBoxes(baseMask, 0, 'add') + '</div>'
      + '<div class="ff">'
      // type=text 而非 number：number 会拒绝 "1万" 这种内容，浏览器直接清空输入。
      // 真正的整数存在 dataset.raw 里，由 NumUnitInput 负责显示与解析。
      + '<input type="text" id="ugrant-add-limit" inputmode="numeric"'
      + ' data-unit-input="1" data-exact-for="ugrant-add-limit-exact"'
      + ' value="1000000" placeholder=" ">'
      + '<label>token 总额度</label></div>'
      // 实时精确值：输入框显示可能带小数（如 123.46万），
      // 这里给出不带进位的原始数字，避免「看到 123.46万 但不知道确切是多少」
      + '<p class="ff-hint">精确值：<b id="ugrant-add-limit-exact">1,000,000</b>'
      + '<span class="muted">（边打边自动进位，可直接写 100万 / 1.5万 / 2千）</span></p>'
      + '<p class="ff-hint">0 = 不限量；这份用完/到期后自动失效，不影响其它份</p>'
      + '<div class="ff" style="margin-top:12px;">'
      + '<select id="ugrant-add-mode">' + modeOpts + '</select><label>扣费模式</label></div>'
      + '<div class="ff" style="margin-top:12px;max-width:180px;">'
      + '<input type="number" id="ugrant-add-days" min="0" max="3650"'
      + ' value="' + (d.default_expire_days || 7) + '" placeholder=" ">'
      + '<label>有效天数</label></div>'
      + '<p class="ff-hint">天后到期（0 = 永不过期）</p>'
      + '<div class="ff" style="margin-top:12px;">'
      + '<select id="ugrant-add-kind" name="kind">' + kindOptions('gift') + '</select>'
      + '<label>额度包类型</label></div>'
      + '<p class="ff-hint">赠送包：能用高档模型，但每分钟限速仍按账号等级；'
      + '付费包：限速按包内档位（用户付了钱就该爽用）</p>'
      // 版本（2026-12-13）：决定峰时能不能用，是「发哪种包」的核心差别
      + '<div class="ff" style="margin-top:12px;">'
      + '<select id="ugrant-add-version">' + versionOptions('100') + '</select>'
      + '<label>额度包版本</label></div>'
      + '<p class="ff-hint">高峰版全天可用；均衡版峰时最多用一半；'
      + '谷价版峰时一分都不能用（同价给的额度最多）</p>'
      + '<div class="ff" style="margin-top:12px;">'
      + '<input type="text" id="ugrant-add-remark" maxlength="200" value="" placeholder=" ">'
      + '<label>备注（可选）</label></div>'
      + '<p class="ff-hint">写点备注便于以后区分是哪次赠送，例：11月活动补发</p>'
      + '</div>';
  }

  /**
   * 构建弹窗 HTML
   * @param {object} u 用户行
   * @param {object} d user_grant_get 返回的现状（含 batches 逐批明细）
   * @returns {string}
   */
  function build(u, d) {
    const g = d.grant || {};
    const baseMask = +d.base_mask || 0;
    const batches = d.batches || [];
    const active = batches.filter(b => b.status === 'active');

    // 汇总条：多份时最需要的是「合计还剩多少、哪份最先到期」
    let summary;
    if (!batches.length) {
      summary = '<p class="hint" style="margin:0 0 10px;">该用户当前<b>没有</b>额外额度，'
        + '仅能使用「' + T(KeyTiers.describe(baseMask)) + '」档。</p>';
    } else {
      const rem = +g.token_remain;
      const remText = rem < 0 ? '不限量' : num(rem);
      summary = '<div style="margin:0 0 10px;">'
        + '<p class="hint" style="margin:0 0 6px;">共 <b>' + batches.length + '</b> 份，'
        + '其中生效中 <b>' + active.length + '</b> 份；合计剩余 <b>' + T(remText) + '</b> token'
        + (g.earliest_expire ? '；<b>' + T(g.earliest_expire) + '</b> 有一份先到期' : '') + '</p>'
        + '<p class="hint" style="margin:0;font-size:var(--fs-1, 11px);">各份独立到期：一份作废不影响其它份。'
        + '合计档位：' + T(g.tier_names || '无') + '</p></div>';
    }

    return '<div class="modal" style="max-width:640px;max-height:85vh;overflow-y:auto;">'
      + '<button class="modal-close" data-close>×</button>'
      + '<h3>额外额度 · ' + T(u.username) + '</h3>'
      + '<p class="modal-sub">当前等级：' + T(d.level_name || KeyTiers.levelName(d.level))
      + '（本来可用：' + T(KeyTiers.describe(baseMask)) + '）</p>'
      + summary
      + (batches.length
        ? '<div class="usec"><label style="margin-top:0;">已有额度（按批次）'
        + '<span class="fld-tip">每份各自到期，互不影响</span></label>'
        + Batches.filterBoxes()
        + '<div id="ugrant-batch-list">'
        + Batches.renderList(batches, baseMask, true, true) + '</div></div>'
        : '')
      + addForm(d)
      + '<div class="usec"><label style="margin-top:0;">密钥消耗明细'
      + '<span class="fld-tip">哪把密钥在花这份额度</span></label>'
      + '<div id="ugrant-usage" class="muted" style="font-size:var(--fs-1, 11px);">加载中…</div></div>'
      + '<div class="modal-actions" style="flex-wrap:wrap;gap:8px;">'
      + (batches.length ? '<button type="button" class="btn danger sm" id="ugrant-del-all">收回全部</button>' : '')
      + '<button type="button" class="btn ghost" data-close>关闭</button>'
      + '<button type="button" class="btn primary" id="ugrant-add">新增这份</button>'
      + '</div></div>';
  }

  /** 单批「改这份」展开的编辑表单 */
  function editForm(b, d) {
    const baseMask = +d.base_mask || 0;
    const modes = d.deduct_modes || [];
    const modeOpts = modes.map(m =>
      '<option value="' + (+m.v) + '"' + (+m.v === +b.deduct_mode ? ' selected' : '') + '>'
      + T(m.name) + '</option>').join('');
    return '<div id="ugrant-edit-tiers-' + b.id + '">' + tierBoxes(baseMask, b.tier_mask, 'edit' + b.id) + '</div>'
      + '<div class="ff"><input type="text" id="ugrant-edit-limit-' + b.id + '" inputmode="numeric"'
      + ' data-unit-input="1" data-exact-for="ugrant-edit-limit-exact-' + b.id + '"'
      + ' value="' + (+b.token_limit) + '" placeholder=" ">'
      + '<label>token 总额度</label></div>'
      + '<p class="ff-hint">精确值：<b id="ugrant-edit-limit-exact-' + b.id + '">' + T(num(b.token_limit)) + '</b>'
      + '<span class="muted">（边打边自动进位）</span></p>'
      + '<p class="ff-hint">0 = 不限量；已用 ' + T(num(b.token_used)) + '，改上限不会清零已用量。'
      + '可直接写 <b>100万</b> / <b>1.5万</b></p>'
      + '<div class="ff" style="margin-top:10px;">'
      + '<select id="ugrant-edit-mode-' + b.id + '">' + modeOpts + '</select><label>扣费模式</label></div>'
      // 编辑时也要能改类型：发错了「赠送/付费」必须能就地纠正，
      // 否则只能收回重发，而收回会连已用量一起丢
      + '<div class="ff" style="margin-top:10px;">'
      + '<select id="ugrant-edit-kind-' + b.id + '">' + kindOptions(b.kind) + '</select>'
      + '<label>额度包类型</label></div>'
      // 版本也要能就地纠正：发错版本只能靠这里改，收回重发会丢已用量
      + '<div class="ff" style="margin-top:10px;">'
      + '<select id="ugrant-edit-version-' + b.id + '">' + versionOptions(b.version) + '</select>'
      + '<label>额度包版本</label></div>'
      + '<div class="ff" style="margin-top:10px;max-width:180px;">'
      + '<input type="number" id="ugrant-edit-days-' + b.id + '" min="0" max="3650"'
      + ' value="' + (b.expire_at ? '' : 0) + '" placeholder=" ">'
      + '<label>有效天数</label></div>'
      + '<p class="ff-hint">当前到期：' + (b.expire_at ? T(b.expire_at) : '永不过期')
      + '；填天数会从今天重算（0 = 永不过期）</p>'
      + '<div style="display:flex;gap:6px;margin-top:10px;">'
      + '<button type="button" class="btn ghost sm" data-act="edit-cancel" data-batch="' + b.id + '">取消</button>'
      + '<button type="button" class="btn primary sm" data-act="edit-save" data-batch="' + b.id + '">保存这份</button>'
      + '</div>';
  }

  // renderBatchList 供动作层在勾选变化时重绘列表（见 admin-user-grant-actions.js）
  return { build, editForm, renderBatchList: Batches.renderList };
})();
