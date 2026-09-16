## 目标

修正上一版代理改动的粗糙之处，围绕你的 5 点反馈重新设计：保留订阅商分组、节点排序、多地址测速取中位数、测速期间可换节点、模式说明。

## 现状与根因

1. **分组丢了**：上一版用 proxy-providers 重写 gen-config.php，丢掉了订阅商自带的完整分组（宝可梦/AI服务/各国节点/流媒体等）。当前线上 config.yaml 其实是订阅商完整配置（规则模式，分组齐全），只是我上一版改坏了。
2. **排序**：节点列表无排序。
3. **测速地址**：`mihomo_delay()` 只用单个 gstatic 地址。
4. **测速期间无法换节点**：前端 `admin-proxy-nodes.js` 测速时行点击被拦截。
5. **模式**：当前是规则模式（mode: rule）+ HTTP 代理端口 7890，PHP cURL 只能走这个端口，TUN 虚拟网卡对 PHP 无效。规则模式就是对的，无需改代码，只需在界面说明。

## 改动方案

### 1. gen-config.php 恢复为保留订阅商分组（核心修复）
- **单订阅**（当前主场景）：原样保存订阅 YAML（保留订阅商完整分组和 rules），只做安全调整（allow-lan:false、bind-address、mixed-port）。恢复上一版破坏的行为。
- **多订阅**（≥2 个）：纯文本解析每个订阅 YAML 的 `proxies:` 和 `proxy-groups:` 段，合并时**每个订阅的分组名加前缀**（如 `订阅1-宝可梦`），同步更新分组内引用的节点/分组名，生成总 `AI服务` 分组引用所有订阅的 `AI服务` 分组，合并 rules。PHP 环境无 yaml 扩展，用正则解析行内格式（订阅商 YAML 的 proxies/proxy-groups 都是单行 `- { name:..., type:... }` 格式）。

### 2. proxy-mihomo.php：多地址测速取中位数
- `mihomo_delay()` 改为对多个测试地址（gstatic、cloudflare、google 等）测速，取**中位数**作为节点延迟。
- `mihomo_nodes()` 增强：`groups` 从 `[分组名=>当前选中]` 改为 `[分组名=>['now'=>..., 'all'=>[...]]]`，供前端渲染分组树。

### 3. admin-proxy-nodes.js：分组树 + 排序 + 测速期间可换节点
- **分组树**：显示订阅商分组（AI服务/宝可梦/各国节点等），点击分组展开显示该分组节点，点击节点切换。
- **排序**：节点列表按延迟（默认）或名称排序，加排序切换按钮。
- **测速期间可换节点**：修复测速时行点击被拦截的问题，测速期间仍可点击切换节点。

### 4. admin-proxy.js：模式说明
- 界面加一行说明：当前为规则模式，AI 域名走 AI服务 分组，国内直连，国外走代理。

## 验证
- 单订阅：gen-config.php 生成的 config.yaml 保留订阅商完整分组（对比当前线上 config.yaml）
- 多订阅：两个订阅合并后分组加前缀、AI服务 引用所有订阅
- 节点界面：分组树显示、排序生效、测速期间可切换
- 测速：多地址取中位数

## 涉及文件
- proxy/gen-config.php（恢复单订阅原样保存 + 多订阅前缀合并）
- common/proxy-mihomo.php（多地址测速、mihomo_nodes 增强）
- static/js/admin-proxy-nodes.js（分组树、排序、测速期间可换节点）
- static/js/admin-proxy.js（模式说明）

## 说明
- 上一版已完成的改动（去掉节点过滤、修复切换节点 204 bug、自动切换节点、多订阅存储/API/UI）保留，本次只修正 gen-config.php 的分组问题和前端体验。
- 当前线上 config.yaml 是订阅商完整配置，本次 gen-config.php 恢复后与之一致，无需重启 mihomo（除非你配置了多订阅）。