/* ============================================================
   管理端 · 退款审核主控（admin-refunds.js）

   挂在「订单管理」页（yqapi/orders.html）下半部分：mount(#refund-host) 之后
   自己拉数据 → 渲染 → 绑筛选/翻页/审核按钮。订单列表与退款列表互不干扰。

   依赖：api.js、common.js、admin-refunds-render.js
   ============================================================ */
'use strict';

window.AdminRefunds = (() => {
  const R = window.AdminRefundsRender;
  let host = null;
  const filter = { status: 'PENDING', q: '', page: 1 };

  /** 把本模块挂到某个容器上（容器由订单页渲染时创建） */
  function mount(el) {
    if (!el || !R) return;
    host = el;
    load();
  }

  async function fetchData() {
    const qs = new URLSearchParams();
    if (filter.status) qs.set('status', filter.status);
    if (filter.q) qs.set('q', filter.q);
    qs.set('page', filter.page);
    return Api.call('/api/admin.php?route=refund_list&' + qs.toString(), {}, true);
  }

  async function load() {
    if (!host) return;
    let d;
    try {
      d = await fetchData();
    } catch (e) {
      host.innerHTML = '<p class="empty">退款申请加载失败：'
        + R.T((e && e.message) || '未知错误') + '</p>';
      return;
    }
    host.innerHTML = R.panelHTML(d || {}, filter);
    bind();
  }

  function bind() {
    const st = document.getElementById('rf-status');
    const q = document.getElementById('rf-q');
    const btn = document.getElementById('rf-search');
    const apply = () => {
      filter.status = st ? st.value : '';
      filter.q = q ? q.value.trim() : '';
      filter.page = 1; // 换筛选必须回第一页，否则可能落在空页
      load();
    };
    if (btn) btn.addEventListener('click', apply);
    if (st) st.addEventListener('change', apply);
    if (q) q.addEventListener('keydown', ev => {
      if (ev.key === 'Enter') { ev.preventDefault(); apply(); }
    });

    host.querySelectorAll('[data-rf-page]').forEach(b => {
      b.addEventListener('click', () => {
        if (b.disabled) return;
        filter.page = +b.dataset.rfPage || 1;
        load();
      });
    });
    host.querySelectorAll('[data-approve]').forEach(b => {
      b.addEventListener('click', () => review(b, 1));
    });
    host.querySelectorAll('[data-reject]').forEach(b => {
      b.addEventListener('click', () => review(b, 0));
    });
  }

  /** 从同一行的输入框取金额与备注 */
  function rowInputs(id) {
    const amt = host.querySelector('.rf-amount[data-id="' + id + '"]');
    const rm = host.querySelector('.rf-remark[data-id="' + id + '"]');
    return {
      amountFen: amt ? Math.round((+amt.value || 0) * 100) : 0,
      remark: rm ? rm.value.trim() : '',
    };
  }

  /**
   * 审核一笔
   *
   * ## 为什么通过前还要二次确认
   *
   * 通过会同时改三处（退款单 / 订单状态 / 作废额度批次），且不可回退
   * （回退要做冲正，见 refund_model.go 的说明）。误点一次要人工修三张表。
   *
   * ## 拒绝必须先有原因
   *
   * 原因会原样呈现给用户，也是政策变更后复核的唯一依据。后端同样校验
   * （adminrefund.go），前端的提前拦截只是省一次往返。
   */
  function review(btn, approve) {
    const id = btn.dataset.approve || btn.dataset.reject;
    const { amountFen, remark } = rowInputs(id);
    if (!approve && !remark) {
      App.flash('拒绝必须填写原因', true);
      return;
    }
    const tip = approve
      ? '通过退款 ¥' + (amountFen / 100).toFixed(2) + '？订单将转为「已退款」，该额度批次剩余额度立即作废。'
        + '\n\n注意：本系统不会自动向支付渠道退钱，请到渠道后台手动退款。'
      : '拒绝这笔退款申请？（订单状态不变，用户可再次申请）';
    App.confirmDialog(tip, () => doReview(btn, id, approve, amountFen, remark));
  }

  async function doReview(btn, id, approve, amountFen, remark) {
    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '处理中…';
    try {
      await Api.call('/api/admin.php?route=refund_review', {
        method: 'POST',
        body: { id: +id, approve: approve, amount_fen: amountFen, remark: remark },
        csrf: true,
      });
      App.flash(approve ? '已通过，请到渠道后台手动退款' : '已拒绝', 'ok');
    } catch (e) {
      App.flash((e && e.message) || '审核失败', true);
    } finally {
      btn.disabled = false;
      btn.textContent = label;
      // 无论成功失败都刷新：失败也可能是「已被别的管理员处理」
      load();
    }
  }

  return { mount, reload: load };
})();
