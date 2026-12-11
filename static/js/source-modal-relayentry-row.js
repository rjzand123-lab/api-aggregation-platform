/* ============================================================
   反代渠道编辑弹窗 · 账号凭据行渲染
   ------------------------------------------------------------
   从 source-modal-relayentry.js 拆出（原文件 469 行，超 200 行硬上限）。
   本文件只负责「一行账号」的 HTML：备注 / 凭据 / 账号身份 / 积分 /
   查积分 / 设备身份 / 最近签到 / 健康徽标。

   为什么独立：这段是「按账号」的展示逻辑，与弹窗表单分节、
   与保存流程都没有耦合。改账号行的样式或按钮，不必读表单结构。
   ============================================================ */
'use strict';

const SourceModalRelayEntryRow = (() => {

  /**
   * 账号凭据行（反代：含账号身份 / 积分 / 查积分 / 设备身份 / 最近签到）
   *
   * 三个按钮必须**每个反代协议都有**（需求第 9 条）：
   *   查积分    用本行凭据查余额（不消耗额度）
   *   设备身份  二级弹窗查看/随机 Machine-ID 与 Session-ID（可单条随机或一键随机）
   *   最近签到  展示最近一次签到时间（今天几点 / 昨天 / 具体日期）
   *
   * 为什么都放在账号行内：这些信息都是「按账号」的，放在渠道级会张冠李戴
   * （一个渠道常有多账号，各自积分/签到/设备身份互不相同）。
   */
  function accountRowHtml(k, i) {
    const v = s => (s === undefined || s === null) ? '' : s;
    const ck = k.checkin || {};
    const hl = k.health || {};
    return `
      <div class="skey-row" data-idx="${i}" data-account-key="${App.esc(v(k.account_key))}"
           data-key-id="${+(k.id || 0)}"
           data-checkin-at="${App.esc(ck.last_at || '')}" data-checkin-state="${App.esc(ck.state || '')}"
           data-checkin-next="${App.esc(ck.next_at || '')}" data-checkin-failures="${+(ck.failures || 0)}"
           data-checkin-msg="${App.esc(ck.message || '')}" data-checkin-enabled="${ck.enabled ? '1' : '0'}">
        <input type="text" class="skey-note" placeholder="备注（主账号/备用）" value="${App.esc(v(k.note))}">
        <input type="text" class="skey-val" placeholder="凭据 JSON（登录/上传后自动填入，保存时加密）"
               value="${App.esc(v(k.key_value))}">
        <span class="skey-meta" style="display:none;">
          <span class="skey-acc" data-acc data-fallback="${App.esc(v(k.account))}"></span>
          <!-- 健康度徽标：直接展示该账号此刻能不能用、为什么不能用。
               后端 keyHealthOf 已算好 level/label/seconds，前端只负责渲染，
               避免前后端判定口径漂移（显示「可用」实际却被跳过）。 -->
          ${healthBadge(k)}
          <span class="skey-credit" data-credit data-credit-json="${App.esc(k.credits ? JSON.stringify(k.credits) : '')}"></span>
          <button type="button" class="btn sm ghost skey-credit-btn" data-credit-btn
                  title="用本行凭据查询该账号的剩余积分（不消耗额度）">查积分</button>
          <button type="button" class="btn sm ghost skey-device-btn" data-device-btn
                  title="查看/随机该账号的设备身份（Machine-ID / Session-ID）">设备身份</button>
          <!-- 可用性测试：用本行凭据真实发一次最小对话。
               与「查积分」的区别：查积分只读余额，余额有剩 ≠ 能产出内容
               （账号被风控 / token 半失效 / appId 不配套时读接口照样 200）。
               会消耗极少量额度，故按钮 title 里明示。 -->
          <button type="button" class="btn sm ghost skey-test-btn" data-test-btn
                  title="用本行凭据真实发一次最小对话，验证能否产出内容（消耗极少量额度）">测试</button>
          <span class="skey-checkin" data-checkin title="最近一次签到时间"></span>
          <span class="skey-credit-detail" data-credit-detail style="display:none;"></span>
        </span>
        <label class="skey-en"><input type="checkbox" class="skey-on" ${k.enabled === false ? '' : 'checked'}>启用</label>
        <!-- 共享号（2026-12-11）：接码平台买的临时号勾上，会排在自己固定账号
             之前先烧掉。只影响「同一个源内部先试哪个账号」，不影响源之间的先后。 -->
        <label class="skey-shared" title="共享号：勾上后只要它还能用就优先消耗，用来尽快烧掉接码平台买的临时号"><input type="checkbox" class="skey-sh" ${k.shared ? 'checked' : ''}>共享号</label>
        <!-- 单独启停（2026-11-28）：不走整弹窗保存，点一下立即生效。
             禁用的账号「相当于不存在」——不参与选源与轮换，但数据保留。 -->
        <button type="button" class="btn sm ghost skey-toggle"
                data-enabled="${k.enabled === false ? '0' : '1'}"
                title="${k.enabled === false ? '重新启用该账号，立即恢复参与转发' : '禁用后该账号不参与转发（数据保留，可随时恢复）'}">${k.enabled === false ? '启用' : '禁用'}</button>
        <button type="button" class="btn sm danger skey-del">删除</button>
      </div>`;
  }

  /**
   * 健康度徽标。
   *
   * 只展示「需要管理员注意」的状态，可用的账号也显示一个弱化的「可用」，
   * 这样列表里每行状态一致、不会因为有的行有徽标有的没有而显得错位。
   *
   * 剩余时间格式按量级区分：
   *   限流冷却（分钟级）   → 「45s」
   *   积分用完/额度耗尽    → 「3h20m」或「2d3h」（这类常跨到次日）
   */
  function healthBadge(k) {
    const h = k.health || {};
    const level = h.level || 'ok';
    const label = h.label || '可用';
    const sec = +h.seconds || 0;
    let suffix = '';
    if (sec > 0) {
      // 单位只在数值非 0 时拼接：`(0 || '')` 会拼出「1hm」「2dh」这种
      // 带空单位的怪串（0 是 falsy，但模板里仍接上了后面的单位字母）。
      const part = (v, unit) => (v > 0 ? v + unit : '');
      if (sec >= 86400) {
        suffix = ' · ' + Math.floor(sec / 86400) + 'd' + part(Math.floor(sec % 86400 / 3600), 'h');
      } else if (sec >= 3600) {
        suffix = ' · ' + Math.floor(sec / 3600) + 'h' + part(Math.floor(sec % 3600 / 60), 'm');
      } else if (sec >= 60) {
        // 分钟档：积分用完/额度耗尽的倒计时常在几分钟到几十分钟，
        // 之前一律落到「1200s」这种秒数，读起来要心算，不如「20m」。
        suffix = ' · ' + Math.floor(sec / 60) + 'm';
      } else {
        suffix = ' · ' + sec + 's';
      }
    }
    const titles = {
      ok: '当前可用，参与转发',
      cooling: '撞到限流（分钟级限速），冷却结束后自动恢复',
      quota: '今日额度已耗尽（或日级限流），等到刷新时刻才恢复',
      // 积分用完：反代账号的余额被上游记为 0。恢复途径有两条，都取决于
      // 弹窗「高级选项」里的设置：开了自动签到就到签到时刻，否则到
      // 「额度刷新整点」。倒计时就是算到那个时刻。
      ncredit: '账号积分已用完，恢复前不会参与转发；到点自动签到或额度刷新后恢复',
      busy: '另一请求正在使用该账号（密钥独占租约持有中）',
      degraded: '连续失败已达上限，被自动降级跳过；恢复成功一次即解除',
      off: '已停用，不参与转发',
    };
    return `<span class="skey-health" data-health="${App.esc(level)}"
                  title="${App.esc(titles[level] || '')}">${App.esc(label + suffix)}</span>`;
  }

  return { accountRowHtml, healthBadge };
})();
