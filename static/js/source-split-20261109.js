/* ============================================================
   公共 · API 源分层（admin/sources.html、user/sources.html 共用）
   职责：把 api_sources 行按协议分成「普通接口 / 反代接口」两段，
         并提供反代协议展示名与徽章 HTML。
   判定来源（单一事实来源）：后端 source-list 接口已按 relay_protocols()
         返回 is_relay / relay_name，前端优先用它；仅在旧接口未返回时
         回退到下方 RELAY_NAMES 镜像表（新增反代协议只改 common/relay.php 即可）。
   ============================================================ */
'use strict';

window.SourceSplit = (() => {
  // 回退镜像：仅当后端未返回 is_relay 时使用（正常路径不会走到）
  const RELAY_NAMES = { workbuddy: 'WorkBuddy', qoder: 'Qoder' };
  const str = v => String(v || '');
  const hasOwn = k => Object.prototype.hasOwnProperty.call(RELAY_NAMES, str(k));

  /** 判定是否反代：入参可传协议字符串或源对象（对象优先用后端的 is_relay） */
  function isRelay(arg) {
    if (arg && typeof arg === 'object') {
      if (typeof arg.is_relay === 'boolean') return arg.is_relay;
      return hasOwn(arg.protocol);
    }
    return hasOwn(arg);
  }

  /** 展示名：后端 relay_name 优先，其次镜像表，最后原样返回协议名 */
  function protoName(arg) {
    if (arg && typeof arg === 'object') {
      const named = str(arg.relay_name);
      if (named !== '') return named;
      return hasOwn(arg.protocol) ? RELAY_NAMES[str(arg.protocol)] : str(arg.protocol);
    }
    return hasOwn(arg) ? RELAY_NAMES[str(arg)] : str(arg);
  }

  // 分段：保持后端返回顺序（priority ASC, id ASC），不重排
  const split = srcs => ({
    normal: srcs.filter(s => !isRelay(s)),
    relay: srcs.filter(s => isRelay(s)),
  });

  // 「反代」+ 具体协议名两枚徽章（badge mid 为现有类，不新增 CSS）
  const badge = arg => '<span class="badge sm mid">反代</span> ' +
    '<span class="badge sm mid">' + App.esc(protoName(arg)) + '</span>';

  return { isRelay, protoName, split, badge };
})();
