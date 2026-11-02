/* 代理模式对比测试 - 前端逻辑 */
'use strict';

async function runTest() {
    const resultsDiv = document.getElementById('results');
    
    // 获取API Keys
    const apiKeyOpenAI = document.getElementById('api_key_openai').value.trim();
    const apiKeyAnthropic = document.getElementById('api_key_anthropic').value.trim();
    const apiKeyGoogle = document.getElementById('api_key_google').value.trim();
    
    // 验证至少有一个API Key
    if (!apiKeyOpenAI && !apiKeyAnthropic && !apiKeyGoogle) {
        resultsDiv.innerHTML = '<div class="test-result"><p class="status-badge error">❌ 请至少填写一个 API Key</p></div>';
        return;
    }
    
    // 显示加载状态
    resultsDiv.innerHTML = `
        <div class="test-result">
            <h3>🔄 正在测试...</h3>
            <p class="status-badge pending">⏳ 第1步：测试 HTTP 代理模式</p>
        </div>
    `;
    
    try {
        // 构建查询参数
        const params = new URLSearchParams({
            action: 'test',
            type: 'http',
            api_key_openai: apiKeyOpenAI,
            api_key_anthropic: apiKeyAnthropic,
            api_key_google: apiKeyGoogle,
        });
        
        // 测试HTTP代理模式
        const httpResponse = await fetch(`test_proxy_modes.php?${params.toString()}`);
        const httpData = await httpResponse.json();
        
        if (httpData.error) {
            resultsDiv.innerHTML = `<div class="test-result"><p class="status-badge error">❌ ${App.esc(httpData.error)}</p></div>`;
            return;
        }
        
        // 更新进度
        resultsDiv.innerHTML += `
            <div class="test-result">
                <p class="status-badge pending">⏳ 第2步：测试 TUN 模式（不使用HTTP代理）</p>
            </div>
        `;
        
        // 测试TUN模式
        params.set('type', 'tun');
        const tunResponse = await fetch(`test_proxy_modes.php?${params.toString()}`);
        const tunData = await tunResponse.json();
        
        // 渲染完整结果
        renderFullResults(httpData.http_mode || [], tunData.tun_mode || [], tunData.tun_enabled, tunData.mihomo_running);
        
    } catch (e) {
        resultsDiv.innerHTML = `<div class="test-result"><p class="status-badge error">❌ 测试失败: ${App.esc(e.message)}</p></div>`;
        console.error('测试错误:', e);
    }
}

function renderFullResults(httpMode, tunMode, tunEnabled, mihomoRunning) {
    const resultsDiv = document.getElementById('results');
    let html = '';
    
    // HTTP代理模式结果
    html += renderResultSection('📡 HTTP 代理模式', httpMode, '通过 mihomo HTTP 代理端口转发');
    
    // TUN模式结果
    if (tunEnabled && mihomoRunning) {
        html += renderResultSection('🌐 TUN 模式（无代理）', tunMode, '依赖系统 TUN 虚拟网卡自动路由');
        
        // 对比分析
        if (httpMode.length > 0 && tunMode.length > 0) {
            html += renderComparison(httpMode, tunMode);
        }
    } else {
        html += '<div class="test-result">';
        html += '<h3>🌐 TUN 模式</h3>';
        html += '<p class="status-badge error">❌ ' + (!mihomoRunning ? 'mihomo 未运行' : 'TUN 未启用') + '</p>';
        html += '<div class="notice info">';
        html += '<b>💡 如何启用 TUN 模式：</b><br>';
        html += '1. 在后台"代理设置"中勾选 <b>"TUN 虚拟网卡模式"</b><br>';
        html += '2. 点击"更新订阅"重启 mihomo<br>';
        html += '3. 再次运行测试对比效果';
        html += '</div></div>';
    }
    
    resultsDiv.innerHTML = html;
}

function renderResultSection(title, results, description) {
    if (!results || !results.length) {
        return '<div class="test-result"><p>无数据</p></div>';
    }
    
    let html = `<div class="test-result"><h3>${title}</h3>`;
    html += `<p style="color: var(--text-secondary); font-size: 13px; margin-bottom: 15px;">${description}</p>`;
    html += '<table class="result-table">';
    html += '<tr><th>API</th><th>状态</th><th>耗时</th><th>HTTP码</th><th>详情</th></tr>';
    
    results.forEach(r => {
        const statusClass = r.success ? 'success' : 'error';
        const statusText = r.success ? '✅ 成功' : '❌ 失败';
        html += `<tr>
            <td><b>${App.esc(r.name)}</b></td>
            <td><span class="status-badge ${statusClass}">${statusText}</span></td>
            <td class="metric">${r.time_ms} ms</td>
            <td class="metric">${r.http_code || '-'}</td>
            <td>${App.esc(r.details || r.error || '-')}</td>
        </tr>`;
    });
    
    html += '</table>';
    
    // 统计信息
    const successCount = results.filter(r => r.success).length;
    const failCount = results.length - successCount;
    const avgTime = Math.round(results.reduce((s, r) => s + (r.time_ms || 0), 0) / results.length);
    const minTime = Math.min(...results.map(r => r.time_ms || 0));
    const maxTime = Math.max(...results.map(r => r.time_ms || 0));
    
    html += '<div class="stats-box">';
    html += `<div class="stat-item">
        <div class="stat-value" style="color: ${successCount === results.length ? 'var(--ok)' : 'var(--red)'}">${successCount}/${results.length}</div>
        <div class="stat-label">成功/总数</div>
    </div>`;
    html += `<div class="stat-item">
        <div class="stat-value">${Math.round(successCount/results.length*100)}%</div>
        <div class="stat-label">成功率</div>
    </div>`;
    html += `<div class="stat-item">
        <div class="stat-value">${avgTime}ms</div>
        <div class="stat-label">平均耗时</div>
    </div>`;
    html += `<div class="stat-item">
        <div class="stat-value">${minTime}~${maxTime}ms</div>
        <div class="stat-label">耗时范围</div>
    </div>`;
    html += '</div></div>';
    
    return html;
}

function renderComparison(httpRes, tunRes) {
    const httpSucc = httpRes.filter(r => r.success).length;
    const tunSucc = tunRes.filter(r => r.success).length;
    const httpAvg = Math.round(httpRes.reduce((s, r) => s + (r.time_ms || 0), 0) / httpRes.length);
    const tunAvg = Math.round(tunRes.reduce((s, r) => s + (r.time_ms || 0), 0) / tunRes.length);
    
    const httpSuccessRate = Math.round(httpSucc/httpRes.length*100);
    const tunSuccessRate = Math.round(tunSucc/tunRes.length*100);
    const succDiff = tunSuccessRate - httpSuccessRate;
    const timeDiff = httpAvg - tunAvg;
    
    let html = '<div class="test-result"><h3>📈 对比分析</h3>';
    html += '<table class="result-table">';
    html += '<tr><th>指标</th><th>HTTP代理</th><th>TUN模式</th><th>差异</th></tr>';
    
    html += `<tr><td><b>成功率</b></td><td>${httpSuccessRate}%</td><td>${tunSuccessRate}%</td>`;
    html += `<td style="font-weight: bold; color: ${succDiff > 0 ? 'var(--ok)' : (succDiff < 0 ? 'var(--red)' : 'var(--text)')}">`;
    html += `${succDiff > 0 ? '✅ +' : (succDiff < 0 ? '❌ ' : '➡️ ')}${Math.abs(succDiff)}%</td></tr>`;
    
    html += `<tr><td><b>平均耗时</b></td><td>${httpAvg}ms</td><td>${tunAvg}ms</td>`;
    html += `<td style="font-weight: bold; color: ${timeDiff > 0 ? 'var(--ok)' : (timeDiff < 0 ? 'var(--red)' : 'var(--text)')}">`;
    html += `${timeDiff > 0 ? '✅ 快 ' : (timeDiff < 0 ? '❌ 慢 ' : '➡️ ')}${Math.abs(timeDiff)}ms</td></tr>`;
    
    html += '</table>';
    
    // 结论建议
    html += '<div class="notice ';
    if (succDiff > 0 && timeDiff > 0) {
        html += 'ok">💡 <b>结论：</b>TUN 模式在成功率和速度上都优于 HTTP 代理，<b>强烈建议保持启用</b>。';
    } else if (succDiff > 0) {
        html += 'ok">💡 <b>结论：</b>TUN 模式成功率更高，但速度差异不大，建议保持启用。';
    } else if (timeDiff > 0) {
        html += 'ok">💡 <b>结论：</b>TUN 模式速度更快，但成功率相同，可根据需求选择。';
    } else if (succDiff === 0 && timeDiff === 0) {
        html += 'info">💡 <b>结论：</b>两种模式表现完全一致，可根据实际需求选择。';
    } else {
        html += 'info">💡 <b>结论：</b>HTTP 代理模式略优，但差异不大。';
    }
    html += '</div></div>';
    
    return html;
}
