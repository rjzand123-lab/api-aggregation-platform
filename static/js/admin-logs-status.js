/* 请求日志状态徽标：0=失败 1=成功 2=进行中，三处视图共用这一份判据。
 * 旧代码 `+i.status ? 成功 : 失败` 会把 2 判成成功。
 */
'use strict';
{
  const PENDING = 2;

  /** 状态徽标 HTML（T 为转义函数，保持与页面其它处同源） */
  function badge(status) {
    const v = +status;
    if (v === PENDING) return '<span class="badge warn" title="请求已接收，上游还没返回；返回后这一行会自动补齐">进行中</span>';
    if (v === 1) return '<span class="badge ok">成功</span>';
    return '<span class="badge err">失败</span>';
  }

  /** 是否进行中（分组计数要把它们单列，不能算进成功或失败） */
  function isPending(status) {
    return +status === PENDING;
  }

  window.LogsStatus = { badge, isPending, PENDING };
}