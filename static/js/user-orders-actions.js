/* ============================================================
   用户端 · 我的订单 · 行内动作（退款 / 续付 / 取消）
   职责：订单列表三个行内动作的「二次确认 → 提交 → 刷新」流程：
         申请退款、续付（重新建单后拉起支付窗）、取消未支付订单。
         只操作传入的按钮与后端接口，列表渲染/筛选/翻页不在这里。
   关联：从 user-orders.js 拆出（原文件 221 行，200 目标线之上；
         主控同时管「列表装配」与「三条不可逆动作的确认文案与错误处理」，
         是两件可独立理解的事，按职责拆）。列表主控见 user-orders.js，
         HTML 生成见 user-orders-render.js。
         刷新由主控经 create({ load }) 注入，本文件不自己取全局 load，
         以免与主控的 filter 状态脱节（刷新必须带上当前筛选与页码）。
   ============================================================ */
'use strict';

window.UserOrdersActions = (() => {
  /** 依赖注入：与 user-shop-buy / source-modal-relay-* 同一套做法 */
  function create(deps) {
    const load = (deps && deps.load) || function () {};

    /**
     * 申请退款（2026-12-07）
     *
     * ## 为什么必须先二次确认
     *
     * 提交后进入人工审核队列：运营会按「该订单额度已用比例」算出可退金额，
     * 反复提交/撤回只会增加人工成本（后端幂等，重复提交返回已有那条）。
     * 这是一个不可撤销的流程起点，且按钮紧挨着「支付于…」的说明文字，
     * 误触代价是给运营多派一条工单。
     *
     * ## 为什么原因可选
     *
     * 原因只是给审核人的补充信息，不是判据（判据是服务端算的金额 + 政策）。
     * 强制填理由会让用户随手打「1」，反而降低信息质量；留空时后端存空串。
     */
    function applyRefund(btn) {
      if (btn.disabled) return;
      const no = btn.dataset.refund;
      App.confirmDialog(
        '提交后将进入人工审核：按该订单额度已用比例折算可退金额，已用部分不退。'
        + '审核通过后由客服线下退款，不会自动退回支付渠道。',
        () => doApplyRefund(btn, no),
      );
    }

    async function doApplyRefund(btn, no) {
      const label = btn.textContent;
      btn.disabled = true;
      btn.textContent = '提交中…';
      try {
        const d = await Api.call('/api/user.php?route=user_refund_apply', {
          method: 'POST',
          body: { out_trade_no: no },
          csrf: true,
        });
        App.flash(d && d.duplicated ? '已提交过退款申请，请等待审核' : '退款申请已提交，请等待审核');
        load();
      } catch (e) {
        App.flash((e && e.message) || '提交失败', true);
        // 失败也刷新：可能是订单状态刚好变了（例如已退款），刷新让用户看到真相
        load();
      } finally {
        btn.disabled = false;
        btn.textContent = label;
      }
    }

    /**
     * 续付：让后端新建一笔订单，然后复用购买页的支付弹窗
     *
     * ## 为什么不是「打开旧支付链接」
     *
     * 旧单的 expire_at 已过、平台侧那张单也可能已关闭，打开是一张付不了的
     * 页面。后端 pay_repay 会关旧单、归还库存、按原商品重新建单，
     * 用户看到的是同一件商品同样的价格，只是订单号变了。
     *
     * ## 为什么要带 app_type
     *
     * 平台用它决定用「电脑网站支付」还是「手机网站支付」，选错不报错、
     * 只表现为收银台打不开。这里按当前设备传，与购买页同口径。
     */
    function repay(btn) {
      if (btn.disabled) return;
      const no = btn.dataset.repay;
      // 与购买页同一套逻辑：app_type 是下单参数，必须先选再建单。
      // 续付本质是「重新建一笔」，所以同样需要问用户用扫码还是拉起 App。
      if (!window.PayMethod || typeof window.PayMethod.choose !== 'function') {
        doRepay(btn, no, '');
        return;
      }
      window.PayMethod.choose({ subject: '续付订单' }, m => doRepay(btn, no, m));
    }

    async function doRepay(btn, no, appType) {
      const old = btn.textContent;
      btn.disabled = true;
      btn.textContent = '下单中…';
      try {
        const d = await Api.call('/api/user.php?route=pay_repay', {
          method: 'POST',
          body: { out_trade_no: no, app_type: appType },
          csrf: true,
        });
        if (!window.WalletShopPay || typeof window.WalletShopPay.show !== 'function') {
          App.flash('支付模块未加载，请强制刷新页面（Ctrl+F5）后重试', true);
          return;
        }
        // 到账后刷新列表：订单状态要从「待支付」变成「已支付」，
        // 而新订单号也会出现在列表里
        window.WalletShopPay.show(d, { name: d.subject || '' }, load);
      } catch (e) {
        App.flash((e && e.message) || '续付失败', true);
      } finally {
        btn.disabled = false;
        btn.textContent = old;
      }
    }

    /**
     * 取消未支付订单
     *
     * ## 为什么值得做
     *
     * 库存是「下单即扣」的。用户反悔后，那份货要等 expire_at 到期（30 分钟）
     * 才由扫单任务归还。这半小时里货架显示售罄、别人买不到——只是一个人
     * 点了下单没付钱，却让一件商品白等半小时。
     *
     * 用户主动取消能立刻放回库存。
     *
     * ## 为什么必须二次确认
     *
     * 取消后这张单**不能再付**（要重新下单，价格可能已变）。这是一个不可
     * 逆动作，且按钮就在「继续支付」旁边——误触代价不小。
     */
    function cancel(btn) {
      if (btn.disabled) return;
      const no = btn.dataset.cancel;
      // App.confirmDialog 是回调式（msg, onOk），不是 Promise
      App.confirmDialog(
        '取消后订单将关闭，库存立即释放。若还想购买需要重新下单（价格可能已调整）。',
        () => doCancel(btn, no),
      );
    }

    async function doCancel(btn, no) {
      const label = btn.textContent;
      btn.disabled = true;
      btn.textContent = '取消中…';
      try {
        await Api.call('/api/user.php?route=pay_cancel', {
          method: 'POST', body: { out_trade_no: no }, csrf: true,
        });
        App.flash('订单已取消，库存已释放');
        load();
      } catch (e) {
        App.flash((e && e.message) || '取消失败', true);
        // 失败时也刷新：可能是「刚好付款成功」导致取消被拒，
        // 刷新让用户看到真实状态而不是一个失效的按钮
        load();
      } finally {
        btn.disabled = false;
        btn.textContent = label;
      }
    }

    return { applyRefund: applyRefund, repay: repay, cancel: cancel };
  }

  return { create: create };
})();
