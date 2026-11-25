/* ============================================================
   API聚合网站 · 反代操作区「获取模型 / 实测档位」
   ------------------------------------------------------------
   本文件从 source-modal-relay-ops.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        围绕「一次上游调用」的两个动作：拉模型目录、实测思考档位
     -login.js     登录轮询
     -automation.js 自动化设置（积分刷新间隔 / 签到模式）
     主文件        RelayOps.create 编排（对外接口不变）

   为什么和登录分开：登录是「拿凭据」，这两个是「用凭据做一次真实调用」，
   副作用与失败形态完全不同（前者轮询状态，后者消耗积分）。
   依赖：App.flash
   ============================================================ */
'use strict';

const RelayOpsProbe = (() => {

  /** 从 API 获取模型（带倍率/视觉/工具能力），交给主面板渲染 */
  async function fetchModels(c) {
    const { call, needCred, ctx } = c;
    const cred = needCred(); if (!cred) return;
    const tip = document.getElementById('relay-probe-tip');
    tip.className = 'relay-tip';
    tip.style.display = 'block'; tip.textContent = '获取模型中…';
    try {
      const r = await call('wb_fetch_models', { credential: cred });
      if (ctx.onModels) ctx.onModels(r.models || [], r.url || '');
      const n = (r.models || []).length;
      if (n === 0) {
        tip.className = 'relay-tip is-warn';
        tip.textContent = '上游未返回任何模型' + (r.url ? '（请求地址：' + r.url + '）' : '');
      } else {
        tip.className = 'relay-tip is-ok';
        tip.textContent = '已从 ' + (r.url || '上游') + ' 获取 ' + n
          + ' 个模型；倍率已在下方列表显示（越低越便宜）';
      }
    } catch (e) {
      tip.className = 'relay-tip is-err';
      tip.textContent = '获取失败：' + e.message;
    }
  }

  /** 实测某模型支持的思考档位 */
  async function probe(c) {
    const { call, needCred, ctx } = c;
    const cred = needCred(); if (!cred) return;
    const tip = document.getElementById('relay-effort-tip');
    const model = ctx.firstEnabledModel ? ctx.firstEnabledModel() : '';
    if (!model) { App.flash('请先在下方模型列表中勾选至少一个模型', true); return; }
    tip.className = 'relay-tip';
    tip.style.display = 'block'; tip.textContent = '正在实测「' + model + '」的思考档位（会消耗少量积分）…';
    try {
      const r = await call('wb_probe_effort', { credential: cred, model });
      let msg;
      if (r.validation === 'validating') {
        msg = r.efforts && r.efforts.length
          ? '「' + model + '」支持档位：' + r.efforts.join(' / ') + '（实测 ' + r.requests + ' 次请求）'
          : '「' + model + '」实测不支持任何档位';
      } else if (r.validation === 'non-validating') {
        msg = '「' + model + '」不校验思考档位——传什么都会被接受，因此档位对该模型无意义';
      } else {
        msg = '无法判定（' + (r.reason || '上游响应异常') + '）';
        tip.className = 'relay-tip is-warn';
      }
      tip.textContent = msg;
    } catch (e) {
      tip.className = 'relay-tip is-err';
      tip.textContent = '实测失败：' + e.message;
    }
  }

  return { fetchModels, probe };
})();
