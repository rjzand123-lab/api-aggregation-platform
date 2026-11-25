/* ============================================================
   个人中心 · 密钥管理 — 弹窗（创建密钥、模型列表）
   2026-11-10 版：密钥类型下拉改为「模型档位」多选复选框，复用 KeyTiers 公共组件；
   反代密钥（key_type=6）改为独立勾选框，与公共档位互斥。

   拆分（2026-11-25）：原文件 285 行，超 200 行硬上限，按职责切成 4 个片段模块，
   本文件只保留 window.UserKeysDialogs 汇总，对外接口
   （openCreate / openModels / openQuota / openTiers / openSettings）完全不变：
     user-keys-dialogs-create.js    创建密钥（含只显示一次的密钥弹窗、可勾档位口径）
     user-keys-dialogs-tiers.js     改档位 / 反代
     user-keys-dialogs-settings.js  密钥设置面板 + 消费封顶
     user-keys-dialogs-models.js    可用模型列表
   依赖：key-tiers.js、common.js、api.js、user-common.js、user-keys-compat.js
        （加载顺序见 user/keys.html）
   ============================================================ */
'use strict';

window.UserKeysDialogs = {
  openCreate: () => UserKeysDialogCreate.openCreate(),
  openModels: () => UserKeysDialogModels.openModels(),
  openQuota: key => UserKeysDialogSettings.openQuota(key),
  openTiers: key => UserKeysDialogTiers.openTiers(key),
  openSettings: key => UserKeysDialogSettings.openSettings(key),
};
