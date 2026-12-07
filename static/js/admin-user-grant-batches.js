/* ============================================================
   管理后台 · 用户 · 「额外额度」批次列表渲染（admin-user-grant-batches.js）

   从 admin-user-grant-form.js 拆出（原文件 286 行，超 240 死线）。
   拆分依据是职责：本文件只回答「已有的每一份额度长什么样」——
   进度条、状态徽标、每份的编辑/清零/收回按钮，以及控制列表显示的两枚开关。
   弹窗的整体骨架、新增表单、编辑表单仍在 admin-user-grant-form.js。

   为什么批次行要显示 kind（赠送/付费）：只有付费包会提升限速
   （见 app/rpmtier.go），管理员若看不出某份是哪种，遇到
   「为什么这个用户的限速没变」就只能翻库。

   依赖：admin-user-grant-util.js（T / num / badge）
   ============================================================ */
'use strict';

window.AdminUserGrantBatches = (() => {
  const { T, num, badge } = window.AdminUserGrantUtil;

  /** 进度条（不限量时不显示） */
  function bar(b) {
    if (b.unlimited) return '';
    const pct = Math.max(0, Math.min(100, +b.percent || 0));
    // 快用完时换色：>=90% 红、>=70% 黄，让管理员一眼看到该续发了
    const color = pct >= 90 ? '#ff6b6b' : pct >= 70 ? '#ffa94d' : '#4dd4ac';
    return '<div style="margin:6px 0 2px;height:6px;border-radius:3px;background:rgba(255,255,255,.08);overflow:hidden;">'
      + '<div style="height:100%;width:' + pct + '%;border-radius:3px;background:' + color + ';"></div></div>';
  }

  /**
   * 批次列表的两个显示开关（2026-11-25 需求）。
   *
   * 为什么需要：一个用户可能攒下十几份额度包，全部铺开会把弹窗撑得很长，
   * 而管理员通常只关心「还有效的那几份」。默认两个都勾上：
   *   · 显示具体额度包 —— 不勾选时只留汇总条，弹窗立刻变紧凑
   *   · 隐藏已用完的额度包 —— 已用尽/已过期的不占位置
   *
   * 第二个依赖第一个：不显示列表时，「隐藏已用完」没有任何意义，
   * 所以第一个取消勾选时它必须一并禁用（disabled），避免出现
   * 「勾着一个不起作用的开关」这种自相矛盾的状态。
   */
  function filterBoxes() {
    return '<div class="batch-filters" style="display:flex;flex-wrap:wrap;gap:16px;'
      + 'align-items:center;margin:2px 0 10px;">'
      + '<label style="display:inline-flex;align-items:center;gap:6px;margin:0;font-size:var(--fs-1, 11px);cursor:pointer;"'
      + ' title="取消勾选后只显示上面的汇总条，不展开每份额度包">'
      + '<input type="checkbox" id="ugrant-show-batches" checked> 显示具体额度包</label>'
      + '<label style="display:inline-flex;align-items:center;gap:6px;margin:0;font-size:var(--fs-1, 11px);cursor:pointer;"'
      + ' title="已用尽、已过期、已停用的额度包不再显示">'
      + '<input type="checkbox" id="ugrant-hide-used" checked> 隐藏已用完的额度包</label>'
      + '</div>';
  }

  /**
   * 输出占比徽标（2026-12-07）
   *
   * 为什么必须显示这个数：暂停阈值是「输出占本份额度 1%」，可疑阈值 0.6%。
   * 只显示「已用/总额」时，管理员看不出某个账号离被暂停还有多远——
   * 而那个距离正是他决定「要不要先联系一下」的唯一依据。
   *
   * 达到可疑阈值换黄色：不是错误，只是「值得看一眼」。
   */
  function outTag(b) {
    if (!(+b.token_limit > 0)) return '';
    const pct = +b.out_percent || 0;
    const cls = b.paused ? 'off' : b.suspicious ? 'mid' : '';
    const tip = b.suspicious
      ? '输出占比已达可疑线（0.6%），继续升高到 1% 会自动暂停'
      : '输出占本份额度的比例（1% 自动暂停）';
    return '<span class="badge ' + cls + '" title="' + T(tip) + '">'
      + '输出 ' + pct.toFixed(3) + '%</span>';
  }

  /** 暂停说明（只在被暂停时出现） */
  function pauseNote(b) {
    if (!b.paused) return '';
    return '<p class="hint" style="margin:6px 0 0;font-size:var(--fs-1, 11px);color:#ffa94d;">'
      + '已于 ' + T(b.pause_at || '未知时间') + ' 自动暂停：'
      + T(b.pause_reason || '输出占本份额度超过 1%')
      + '。额度与有效期未改动，核实后可点「恢复使用」。</p>';
  }

  /** 单份额度行 */
  function batchRow(b, baseMask) {
    const remText = b.unlimited
      ? '不限量'
      : '剩 ' + T(num(b.token_remain)) + ' / ' + T(num(b.token_limit));
    // 已失效的批次只能删（清零/改配置无意义），按钮据此显隐。
    // 已暂停的也要给「清零」：暂停往往伴随用量异常，清零是核实后的常用处置。
    const canReset = b.status === 'active' || b.status === 'exhausted' || b.status === 'paused';
    // 赠送/付费徽标：付费包提升限速，赠送包不提升。后端 kind_name 已给出中文
    const kindTag = b.kind === 'paid'
      ? '<span class="badge mid" title="付费包：限速按包内档位">' + T(b.kind_name || '付费') + '</span>'
      : '<span class="badge" title="赠送包：能用高档模型，但限速仍按账号等级">' + T(b.kind_name || '赠送') + '</span>';
    return '<div class="grant-batch" data-batch="' + b.id + '"'
      + ' style="border:1px solid rgba(255,255,255,.10);border-radius:8px;padding:10px 12px;margin-bottom:8px;">'
      + '<div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">'
      + badge(b.status, b.status_name) + kindTag
      + '<b>' + T(b.tier_names || '无档位') + '</b>'
      + '<span class="muted" style="font-size:var(--fs-1, 11px);">' + remText + '</span>'
      + '<span class="muted" style="font-size:var(--fs-1, 11px);">· '
      + (b.expire_at ? '到期 ' + T(b.expire_at) : '永不过期') + '</span>'
      + '<span class="muted" style="font-size:var(--fs-1, 11px);">· 扣费：' + T(b.deduct_name) + '</span>'
      + outTag(b)
      + '</div>'
      + bar(b)
      + pauseNote(b)
      + (b.remark ? '<p class="hint" style="margin:4px 0 0;font-size:var(--fs-1, 11px);">备注：' + T(b.remark) + '</p>' : '')
      + '<div style="display:flex;gap:6px;margin-top:8px;flex-wrap:wrap;">'
      + (b.paused
        ? '<button type="button" class="btn sm" data-act="resume" data-batch="' + b.id + '">恢复使用</button>'
        : '<button type="button" class="btn ghost sm" data-act="edit" data-batch="' + b.id + '">改这份</button>')
      + (canReset ? '<button type="button" class="btn ghost sm" data-act="reset" data-batch="' + b.id + '">清零已用</button>' : '')
      + '<button type="button" class="btn danger sm" data-act="del" data-batch="' + b.id + '">收回这份</button>'
      + '</div>'
      + '<div class="grant-edit" data-edit-for="' + b.id + '" style="display:none;margin-top:10px;'
      + 'border-top:1px dashed rgba(255,255,255,.12);padding-top:10px;"></div>'
      + '</div>';
  }

  /**
   * 按两个开关渲染批次列表。
   *
   * @param {Array}   batches    后端给出的批次明细
   * @param {number}  baseMask   用户本来就能用的档位掩码
   * @param {boolean} showList   是否显示具体额度包
   * @param {boolean} hideUsed   是否隐藏已用完的
   */
  function renderList(batches, baseMask, showList, hideUsed) {
    if (!showList) return '';
    // 「已用完」的判定用后端给的 status，前端不自己算（过期/用尽的边界
    // 依赖站内时区与服务端时间，前端判会漂移）。active 以外的都算失效：
    // exhausted 已用尽 / expired 已过期 / off 已停用。
    // 「已暂停」要跟着「生效中」一起显示：它是有额度、但被我们停掉的包，
    // 正是管理员最需要看到的那一条。按「隐藏已用完」把它藏起来等于
    // 把待处理事项藏起来。
    const list = hideUsed
      ? batches.filter(b => b.status === 'active' || b.status === 'paused')
      : batches;
    if (!list.length) {
      return '<p class="hint" style="margin:0 0 8px;font-size:var(--fs-1, 11px);">没有生效中的额度包'
        + '（共 ' + batches.length + ' 份已用尽/已过期，已按上方开关隐藏）。</p>';
    }
    return list.map(b => batchRow(b, baseMask)).join('');
  }

  /**
   * 绑定两枚显示开关（2026-11-25 需求）
   *
   * 第二个依赖第一个——不展开列表时「隐藏已用完」无意义，所以第一个
   * 取消勾选时第二个要 disabled，避免出现「勾着一个不起作用的开关」。
   *
   * 状态不持久化：每次打开弹窗都回到「两个都勾选」的默认值。理由是这个
   * 弹窗是按用户打开的操作面板，管理员不同次关注点不同，记住上次选择
   * 反而会让人以为「数据没了」（列表被上次的勾选藏起来）。
   *
   * @param {Function} getBatches 返回原始批次数组（数据在打开弹窗时已拿到）
   * @param {Function} getBaseMask 返回用户本来可用的档位掩码
   */
  function bindFilters(getBatches, getBaseMask) {
    const showBox = document.getElementById('ugrant-show-batches');
    const hideBox = document.getElementById('ugrant-hide-used');
    const listBox = document.getElementById('ugrant-batch-list');
    if (!showBox || !hideBox || !listBox) return;

    const redraw = () => {
      hideBox.disabled = !showBox.checked;
      // 防御：form 与 batches 分别带 ?v= 版本号，若浏览器缓存里两者版本
      // 不一致（旧 form 没有 renderList），这里不能抛错把整个弹窗的交互
      // 打断，退化为「列表按初始渲染、开关不生效」即可。
      listBox.innerHTML = renderList(
        getBatches(), getBaseMask(), showBox.checked, hideBox.checked);
    };
    showBox.addEventListener('change', redraw);
    hideBox.addEventListener('change', redraw);
    redraw();
  }

  return { bar, filterBoxes, batchRow, renderList, bindFilters, outTag, pauseNote };
})();
