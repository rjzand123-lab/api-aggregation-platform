/* ============================================================
   API聚合网站 · 反代面板 · Trae 文件位置说明
   职责：在 Trae 面板顶部明确标注「凭据 / 模型目录」两个文件在 Windows 与 macOS
         的完整路径（用户最容易卡在这一步）。抽成独立文件使主面板保持单文件 ≤200 行。
   导出：window.RelayTraePaths（字符串，直接插入面板 HTML）

   2026-11-25 改为折叠：这段路径说明有十几行，默认铺开会把「认证方式」区
   撑得很长，把真正要点的两个上传按钮挤到下面。改用 <details> 折叠，
   默认收起只留一行标题，需要查路径时点开即可——不减少信息量，只降低视觉噪音。
   ============================================================ */
'use strict';

window.RelayTraePaths = `
    <details class="trae-paths" style="margin:8px 0 12px;">
      <summary style="cursor:pointer;font-size:var(--fs-1, 12px);opacity:.85;">
        文件在哪？（Windows / macOS 路径，点开查看）
      </summary>
      <div class="hint" style="line-height:1.7;margin-top:8px;">
        <p style="margin:0 0 6px;"><b>两个文件在同一目录</b>（Trae CN 的 <span class="mono">User/globalStorage/</span>）：</p>
        <p style="margin:0 0 4px;"><b>① storage.json</b> — 登录凭据（必需）</p>
        <p style="margin:0 0 6px 14px;">Windows：<span class="mono">%APPDATA%\\Trae CN\\User\\globalStorage\\storage.json</span><br>
          <span style="opacity:.75;">即 <span class="mono">C:\\Users\\你的用户名\\AppData\\Roaming\\Trae CN\\User\\globalStorage\\storage.json</span></span><br>
          macOS：<span class="mono">~/Library/Application Support/Trae CN/User/globalStorage/storage.json</span></p>
        <p style="margin:0 0 4px;"><b>② state.vscdb</b> — 模型列表 + 思考档位（推荐，与上面同目录）</p>
        <p style="margin:0 0 6px 14px;">Windows：<span class="mono">%APPDATA%\\Trae CN\\User\\globalStorage\\state.vscdb</span><br>
          macOS：<span class="mono">~/Library/Application Support/Trae CN/User/globalStorage/state.vscdb</span></p>
        <p style="margin:0;opacity:.75;">Windows 地址栏输入 <span class="mono">%APPDATA%</span> 回车直达 Roaming。
          跑过导出脚本的话也可改传 <span class="mono">models.json</span>（<span class="mono">~/.dsh/trae-cn/models.json</span>，
          Windows 即 <span class="mono">C:\\Users\\你的用户名\\.dsh\\trae-cn\\models.json</span>）。</p>
      </div>
    </details>`;
