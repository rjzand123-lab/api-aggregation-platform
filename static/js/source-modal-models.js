/* ============================================================
   API聚合网站 · API源弹窗「模型列表」子模块
   职责：模型列表的渲染、手动添加、从 API 获取、一键测速。
   从 source-modal.js 抽出（该文件已超 200 行规则）——这里只处理
   模型这一块的 DOM 与状态，保存逻辑仍由主文件负责。
   依赖：window.SourceModels.create(ctx)

   拆分（2026-11-25）：原文件 229 行，超 200 行硬上限，按职责切成 2 个片段模块，
   本文件只保留 create() 编排，对外接口（renderModels / addModels / mergeFromApi /
   bind）完全不变：
     source-modal-models-render.js  列表渲染与手动添加
     source-modal-models-fetch.js   从 API 获取（合并）+ 一键测速
   ============================================================ */
'use strict';

const SourceModels = (() => {

  /**
   * @param {object} ctx
   * @param {Array}  ctx.models  模型状态数组（引用共享，push 对主文件可见）
   * @param {string} ctx.apiBase /api/admin.php 或 /api/user.php
   * @param {object} ctx.src     编辑中的源（可为 null）
   * @param {bool}   ctx.isAdmin
   * @param {bool}   ctx.isEdit
   */
  function create(ctx) {
    const { models, apiBase, src, isAdmin } = ctx;

    // 固定区域渲染，每行 = 启用勾选 + 模型名 + 倍率 + 能力标记
    // keyword 非空时按模型名包含过滤（大小写不敏感）；data-i 始终保留原始数组索引，
    // 这样勾选事件仍正确写回 models 原数组，与过滤无关
    const renderModels = (keyword = '') => SourceModelsRender.render(models, keyword);

    const addModels = raw => SourceModelsRender.add(models, raw);

    const mergeFromApi = (list, caps) => SourceModelsFetch.merge(models, list, caps);

    function bind() {
      SourceModelsFetch.bind({ models, apiBase, src, isAdmin, render: renderModels });
    }

    return { renderModels, addModels, mergeFromApi, bind };
  }

  return { create };
})();
