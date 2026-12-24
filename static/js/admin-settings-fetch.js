/* ============================================================
   管理后台 · 系统设置 · 取数与兜底（admin-settings-fetch.js）
   职责：把设置页要用的十几组配置一次性取回来，并给每一项定好「读不到时
         按什么契约默认值渲染」——这是本文件唯一的职责。
   关联：从 admin-settings.js 拆出（原文件 208 行，200 目标线之上）。
         那边只剩「装配页面骨架 → 挂各卡片 → 绑定隐藏维护手势」。
         拆开的理由：兜底值是与后端一一对应的契约（字段名写错就会把
         「线上值为空」误显示成 0），集中在一处才好逐条核对；
         而骨架装配是纯前端布局，两者混在一起时 200 行里有一半是
         各卡的默认值对象，读骨架要先跳过它们。
   返回：{ d, m, n, g, rt, pl, cdn, q, rpm, lr, pay, hd, exh, rep, u }；
         主数据（会话/营销/命名）读不到时已提示并返回 null，调用方应中止。
   依赖：api.js（Api.call）、admin-common.js（AdminCommon.apiErr）
   ============================================================ */
'use strict';

window.AdminSettingsFetch = (() => {
  async function load() {
    let d, m, n, g, rt, pl, pu, cdn, q, rpm, us;
    // 这三个是页面的「主数据」：读不到就没有可渲染的东西，提示后中止整页。
    // 其余每项都有契约兜底值，单项失败只影响自己那张卡，不阻塞整页。
    try { d = await Api.call('/api/admin?route=session_settings', {}, true); }
    catch (e) { AdminCommon.apiErr(e); return null; }
    try { m = await Api.call('/api/admin?route=marketing_settings', {}, true); }
    catch (e) { AdminCommon.apiErr(e); return null; }
    try { n = await Api.call('/api/admin?route=naming_settings', {}, true); }
    catch (e) { AdminCommon.apiErr(e); return null; }
    // 调试开关读取失败不应阻塞整页设置
    try { g = await Api.call('/api/admin?route=debug_status', {}, true); }
    catch (e) { g = { enabled: 0, config_default: 0, flag_file: 0, log_bytes: 0 }; }
    // 路由开关同理：失败按契约默认值（索引关 / 对外裸名开）渲染，不阻塞整页。
    // 2026-11-27 补齐「容错与冷却」卡要读的字段（故障转移/冷却/编程参考分阈值），
    // 否则读取失败时那张卡会渲染成 0 或空，管理员会以为线上值被清空了。
    try { rt = await Api.call('/api/admin?route=routing_settings', {}, true); }
    catch (e) {
      rt = {
        use_abilities: 0, expose_bare: 1,
        failover_max_sources: 3, route_cooldown_enabled: 1,
        key_cooldown_sec: 60, quota_cooldown_sec: 3600, credit_cooldown_sec: 3600,
        coding_ref_threshold: 50,
      };
    }
    // 载荷记录开关同理：失败按「关闭」渲染
    try { pl = await Api.call('/api/admin?route=payload_settings', {}, true); }
    catch (e) { pl = { enabled: 0, files: 0, bytes: 0 }; }
    // 客户端身份句改写渠道：失败按空列表渲染（卡片提示刷新），不阻塞整页
    try { pu = await Api.call('/api/admin?route=prompt_unflag_settings', {}, true); }
    catch (e) { pu = { channels: [] }; }
    // 用户自建渠道设置：失败按「不纳入调度 / 不给收益」渲染
    try { us = await Api.call('/api/admin?route=user_source_settings', {}, true); }
    catch (e) { us = { use_user_sources: 0, payout_percent: 0 }; }
    // CDN 真实 IP 同理：失败按「关闭」契约默认值渲染，不阻塞整页
    try { cdn = await Api.call('/api/admin?route=cdn_settings', {}, true); }
    catch (e) { cdn = { cdn_mode: 'off', cdn_trusted_cidrs: '', cdn_ip_header: 'x-forwarded-for', cdn_trust_all: 0, detected_ip: '' }; }
    // 每分钟限速默认值：失败按后端兜底值渲染（四档 10/20/30/45，与后端一致）。
    try { rpm = await Api.call('/api/admin?route=rpm_settings', {}, true); }
    catch (e) {
      rpm = { rpm_level_0: 10, rpm_level_1: 20, rpm_level_2: 30, rpm_level_3: 45,
              level_names: ['初级', '中级', '高级', '最高'] };
    }
    // 2026-12-08 搬走的四组不再在这里取（少四个请求，也少四处「搬走了但取数还在」）：
    //   日志保留期 → 日志页   在线支付 → 订单页
    //   额度包口径 → 商品页   内容安全检测 → 独立页
    // 节假日半价同理：失败按默认（仅 DeepSeek）渲染，不阻塞整页
    let hd;
    try { hd = await Api.call('/api/admin?route=holiday_settings', {}, true); }
    catch (e) {
      hd = {
        mode: 'deepseek',
        options: [
          { v: 'deepseek', label: '仅 DeepSeek 模型（默认）' },
          { v: 'all', label: '全站所有模型' },
          { v: 'off', label: '关闭' },
        ],
        holidays: '',
        note: '仅国庆与春节生效',
      };
    }
    // 质量保障开关同理：失败按设计默认值（全部只观察）渲染，不阻塞整页
    try { q = await Api.call('/api/admin?route=quality_settings', {}, true); }
    catch (e) {
      q = {
        settings: {
          context_guard_mode: '0', context_guard_warn_tokens: '200000', model_identity_guard: '0',
          protocol_validate: '0', param_guard: '0', response_integrity: '0', quality_log_fields: '1',
          auto_probe_enabled: '0',
        },
        meta: { models_total: 0, with_window: 0, with_tools: 0, with_mode: 0 },
      };
    }

    // 复读熔断参数同理：失败按「无可调参数」渲染，不阻塞整页
    let rep;
    try { rep = await Api.call('/api/admin?route=repetition_settings', {}, true); }
    catch (e) { rep = { items: [], effective: {} }; }

    // 界面字号 / 行距同理：失败按「四组默认档 + 各组契约值」渲染，不阻塞整页。
    // options 也给出兜底——读不到后端时单选卡仍能渲染出全部档位（否则整张卡空白，
    // 管理员会以为这个功能没做）。取值必须与 internal/httpsrv/ui-scale.go 的
    // uiScaleGroups 保持一致，改那边记得同步这里。
    let u;
    try { u = await Api.call('/api/admin?route=ui_display_settings', {}, true); }
    catch (e) {
      const g = (keys) => keys.map(([key, label, px]) => ({ key, label, px }));
      u = {
        font_content: 'small', font_nav: 'medium', font_heading: 'small', line_height: 'normal',
        options: {
          font_content: g([['compact', '紧凑', ['11px']], ['small', '小', ['12px']], ['standard', '标准', ['13px']], ['large', '大', ['14px']]]),
          font_nav: g([['small', '小', ['12px']], ['medium', '中', ['14px']], ['large', '大', ['15px']], ['xlarge', '特大', ['16px']]]),
          font_heading: g([['compact', '紧凑', ['14px', '17px', '20px']], ['small', '小', ['15px', '18px', '22px']], ['standard', '标准', ['17px', '21px', '26px']], ['large', '大', ['19px', '24px', '30px']]]),
          line_height: g([['tight', '紧凑', ['1.45']], ['normal', '标准', ['1.65']], ['loose', '宽松', ['1.8']]]),
        },
      };
    }

    // 本地用户系统配置：失败按本地模式 + 空地址兜底，不阻塞整页
    let ua;
    try { ua = await Api.call('/api/admin?route=user_auth_settings', {}, true); }
    catch (e) { ua = { mode: 'local', remote_url: '', mail_api_url: '', mail_from: '', remote_key_set: false, mail_key_set: false }; }

    return { d, m, n, g, rt, pl, pu, cdn, q, rpm, hd, rep, u, ua, us };
  }

  return { load: load };
})();
