/* ============================================================
   管理后台 · 用户 · 「额外额度」弹窗共享工具
   本文件从 admin-user-grant.js 拆出，原文件超 200 行硬上限。
   职责：档位定义、数字格式化、状态徽标，以及**无状态的表单控件片段**
        （档位复选框、赠送/付费下拉）——它们只有「输入值 → HTML」，
        不持有任何状态，放这里是为了让弹窗骨架文件守在 200 行目标线内。
   依赖：common.js（App.esc）
   ============================================================ */
'use strict';

// 显式挂到 window：顶层 const 只创建词法绑定，**不会**成为 window 属性，
// 而 admin-user-grant-batches.js / -form.js 是在顶层解构 window.AdminUserGrantUtil 的，
// 少了这一行它们当场 TypeError，弹窗整块消失（同类坑见 user-wallet-grants.js 末尾）。
window.AdminUserGrantUtil = (() => {
  const T = App.esc;
  // 档位定义：bit 与后端 app.GrantMaskAll 对齐（**只有 bit0-3**）
  //
  // **2026-11-27 修正：删掉重复的「最高」bit16**
  //
  // 旧表有 5 项，最后一项是 { name:'最高', bit:16, is_relay:true }，
  // 于是弹窗里出现两个「最高」——管理员分不清该勾哪个，勾错就发了一份
  // 对权限毫无作用的额度（bit16 已不再被任何判定读取）。
  //
  // 现在：反代渠道等同最高档（后端 TierEffective 把 tier=4 折成 3），
  // 勾「最高」(bit3) 就同时解锁最高档模型与反代渠道，不需要单独一位。
  //
  // bit4 已腾给「专享」，且**专享不能通过额度发放**：它由贡献者身份派生
  // （见后端 TierExclusiveBit），管理员手工发 bit4 等于凭空给人发专享。
  const TIERS = [
    { name: '初级', bit: 1 },
    { name: '中级', bit: 2 },
    { name: '高级', bit: 4 },
    { name: '最高', bit: 8 },
  ];

  /** 千分位数字（token 数量大，不加分隔符读不出量级） */
  function num(n) {
    n = +n || 0;
    if (n < 0) return '不限量';
    return n.toLocaleString('zh-CN');
  }

  /** 状态徽标：颜色区分「生效中 / 已用尽 / 已过期 / 已停用」 */
  function badge(status, name) {
    const cls = status === 'active' ? 'on'
      : status === 'exhausted' ? 'mid'
      : 'off';
    return `<span class="badge ${cls}">${T(name || status || '未设置')}</span>`;
  }

  /**
   * 档位复选框（本来就有权限的置灰但可见）
   *
   * 置灰而非隐藏：隐藏会让人以为「这个档位不存在」，置灰 + 「（本来就有）」
   * 才能表达「这一档是等级自带的，不用额外发」。
   */
  function tierBoxes(baseMask, curMask, idPrefix) {
    return TIERS.map(t => {
      const owned = (baseMask & t.bit) !== 0;
      const checked = (curMask & t.bit) !== 0 || owned;
      const tip = owned ? '该等级本来就能用这一档' : '勾选后额外开放这一档';
      return '<label class="tier-check' + (owned ? ' is-off' : '') + '"'
        + ' style="display:inline-flex;align-items:center;gap:6px;margin:0 14px 8px 0;"'
        + ' title="' + tip + '">'
        + '<input type="checkbox" value="' + t.bit + '" data-role="tier" data-prefix="' + idPrefix + '"'
        + (checked ? ' checked' : '') + (owned ? ' disabled' : '') + '> ' + T(t.name)
        + (owned ? '<span class="muted" style="font-size:var(--fs-1, 11px);">（本来就有）</span>' : '')
        + '</label>';
    }).join('');
  }

  /**
   * 额度包类型下拉（赠送 / 付费）
   *
   * 为什么这个下拉是必须的：赠送包与付费包的唯一差别是**限速是否提升**
   * （赠送包能调高档模型但限速仍按账号原等级，付费包限速按包内档位）。
   * 界面上没有这个控件时，后端 kind 只能吃默认值 'gift'——
   * 等于这个站永远发不出付费包，用户买了额度也拿不到应有的速度。
   *
   * 默认「赠送」而不是「付费」：默认付费等于「谁发额度谁就送提速」，
   * 而赠送包的本意正是「给权限但不提速」。要付费包必须显式选，
   * 这是刻意的摩擦——它跟钱相关。
   *
   * @param {string} cur 当前值（非 'paid' 一律回落 gift）
   */
  function kindOptions(cur) {
    const v = cur === 'paid' ? 'paid' : 'gift';
    return '<option value="gift"' + (v === 'gift' ? ' selected' : '') + '>赠送（限速不提升）</option>'
      + '<option value="paid"' + (v === 'paid' ? ' selected' : '') + '>付费（限速按包内档位）</option>';
  }

  /**
   * 版本下拉（高峰版 / 均衡版 / 谷价版）
   *
   * 三个版本的区别只有一个字：**峰时能不能用**。
   *   高峰版  全天可用（备注无版本标记）
   *   均衡版  峰时最多用掉一半额度（备注带「峰谷各半版」）
   *   谷价版  峰时一分都不能用，只能谷时跑（备注带「谷价版」）
   *
   * 这个下拉发出去的值最终会写进批次备注——峰时约束正是读备注判定的，
   * 所以「选谷价版」就等于「发一份谷时才能用的包」。少了这个控件，
   * 后台就永远只能发高峰版，谷价版额度包只能靠买商品得到。
   *
   * @param {string} cur 当前版本（"100"/"50"/"0"，空按高峰版）
   */
  function versionOptions(cur) {
    const v = cur === '0' ? '0' : (cur === '50' ? '50' : '100');
    return '<option value="100"' + (v === '100' ? ' selected' : '') + '>高峰版（全天可用）</option>'
      + '<option value="50"' + (v === '50' ? ' selected' : '') + '>均衡版（峰时最多用一半）</option>'
      + '<option value="0"' + (v === '0' ? ' selected' : '') + '>谷价版（只能谷时用）</option>';
  }

  return { T, TIERS, num, badge, tierBoxes, kindOptions, versionOptions };
})();
