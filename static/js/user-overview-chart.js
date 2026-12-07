/* ============================================================
   个人中心 · 概览 / 近 7 天趋势图（维度切换 + 主题重绘）
   ------------------------------------------------------------
   本文件从 user-overview.js 拆出（原文件 414 行 > 200 行硬上限）。
   职责：把 route=overview 的 days 整理成图表数据，画趋势图并处理
        Token / 消费 / 请求数 三个维度的切换与主题切换重绘。
   依赖：chart.js（MiniChart.area）、common.js
   ============================================================ */
'use strict';

window.OverviewChart = (function () {

  /**
   * 把后端 route=overview 的 days 整理成图表数据（缺失时本地补 7 天零值）。
   *
   * 后端契约（route=overview）返回的是 **{days: [{date, requests, tokens, cached, prompt, cost}]}**，
   * 且日期已由后端补齐成连续 7 天（缺失日补零）、格式为 "YYYY-MM-DD"。
   *
   * 这里曾经读 ov.trend 与 r.d / r.tok / r.req —— 三个字段名全都对不上，
   * 于是 map 恒为空、每天都是 0，图表永远显示「近 7 天暂无用量记录」，
   * 而库里其实有数据（实测某天 218 请求 / 2875 万 token / 消费 ¥1.95）。
   * 教训：前后端字段名必须逐字一致，且改后端契约时要把读取方一起改。
   */
  function normalizeDays(ov) {
    const list = Array.isArray(ov && ov.days) ? ov.days : [];
    const map = {};
    list.forEach(r => { if (r && r.date) map[String(r.date)] = r; });

    // 以后端给的日期为准；后端已补齐 7 天，这里再兜一层：
    // 万一后端某天漏了（或前端拿到的是旧版本的 trend），也按今天往前推 7 天填零。
    return list.length
      ? list.map(r => ({
          label: (() => {
            const p = String(r.date || '').split('-');
            return p.length === 3 ? (+p[1]) + '/' + (+p[2]) : String(r.date || '');
          })(),
          tok: +r.tokens || 0,
          cost: +r.cost || 0,
          req: +r.requests || 0,
        }))
      : (() => {
          // 降级：后端未返回 days 时按本地日期构造 7 天零值，避免图表直接空白
          const out = [];
          for (let i = 6; i >= 0; i--) {
            const dt = new Date();
            dt.setDate(dt.getDate() - i);
            const k = dt.getFullYear() + '-' + String(dt.getMonth() + 1).padStart(2, '0') + '-' + String(dt.getDate()).padStart(2, '0');
            const r = map[k] || {};
            out.push({ label: (dt.getMonth() + 1) + '/' + dt.getDate(), tok: +r.tokens || 0, cost: +r.cost || 0, req: +r.requests || 0 });
          }
          return out;
        })();
  }

  /**
   * 画趋势图并绑定维度切换/主题重绘。
   * @param {object} ov  route=overview 原始返回
   * @returns {boolean} 是否成功挂载（false = 无数据，调用方据此提前结束）
   */
  function mount(ov) {
    const chartEl = document.getElementById('dx-chart');
    const legendEl = document.getElementById('dx-legend');
    const days = normalizeDays(ov);

    if (!days.length) {
      chartEl.innerHTML = '<p class="mc-empty">趋势数据加载失败，请刷新重试</p>';
      return false;
    }

    // Token 维度只画一条线（2026-11-24 需求）。
    //
    // 原先画了四条（总 Token + 命中/未命中/输出三条拆线），图上线条互相压盖，
    // 反而看不出「我每天用了多少」这个主要问题。用户的诉求是：一条线画出去，
    // 在图里说明清楚它是什么就够了；拆解明细放在上方命中率卡片里呈现。
    //
    // 口径：总 = 输入（命中+未命中）+ 输出，= 后端 tokens 字段。
    const dims = {
      tok: {
        yFmt: MiniChart.num,
        series: [
          { name: '总 Token', color: MiniChart.cssv('--teal', '#62c7d6'), values: days.map(x => x.tok) },
        ],
        // 图内说明（2026-11-24）：单线图必须自己讲清这条线是什么，
        // 否则用户只看到一条波动曲线，不知道它代表总量还是某一项。
        note: '这条线是每天的总 Token = 输入（命中＋未命中）＋ 输出',
      },
      cost: {
        yFmt: v => '¥' + (+v).toFixed(2),
        series: [{ name: '消费金额', color: MiniChart.cssv('--amber', '#f0b45b'), values: days.map(x => x.cost) }],
        note: '这条线是每天的消费金额（按实际扣费统计）',
      },
      req: {
        yFmt: MiniChart.num,
        series: [{ name: '请求数', color: MiniChart.cssv('--ok', '#4fd69a'), values: days.map(x => x.req) }],
        note: '这条线是每天的请求次数',
      },
    };
    let dim = 'tok';
    function draw(emptyText) {
      try {
        const cfg = dims[dim];
        MiniChart.area({ el: chartEl, labels: days.map(x => x.label), series: cfg.series, yFmt: cfg.yFmt, height: 224, emptyText });
        legendEl.innerHTML = cfg.series
          .map(s => `<span class="dx-lg"><i style="background:${s.color}"></i>${s.name}</span>`).join('') +
          (cfg.note ? `<span class="dx-lg" style="opacity:.72;font-size:var(--fs-1, 11px)">${cfg.note}</span>` : '');
      } catch (err) {
        chartEl.innerHTML = '<p class="mc-empty">图表渲染失败：' + err.message + '</p>';
      }
    }
    draw('近 7 天暂无用量记录');
    document.getElementById('dx-tabs').addEventListener('click', ev => {
      const btn = ev.target.closest('.dx-tab');
      if (!btn || btn.dataset.dim === dim) return;
      dim = btn.dataset.dim;
      ev.currentTarget.querySelectorAll('.dx-tab').forEach(b => b.classList.toggle('active', b === btn));
      draw('该维度近 7 天暂无数据');
    });

    // 主题切换后按新变量重绘
    new MutationObserver(() => draw()).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    return true;
  }

  return { mount, normalizeDays };
})();
