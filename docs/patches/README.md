# 外部补丁存档

这里保存**不在本仓库内、但对本项目安全或运行有直接影响**的外部文件改动。
这些文件由系统级服务持有，重装服务会丢失，故在此留档。

## `wiki-indexer-sensitive-files.diff`

**目标文件**：`/root/wiki-knowledge-graph/vector.js`（Repo Wiki MCP 服务的向量索引器，
systemd 单元 `wiki-web.service`）

**为什么需要**：该索引器不读 `.gitignore`，只按扩展名（含 `yaml`/`txt`）全量索引源码，
导致含真实凭据的文件被写进检索库：

- `proxy/config.yaml` → 全部 mihomo 节点密码
- `proxy/sub_url.txt` → 机场订阅 token
- `.keys/enc.key` → 加密主密钥

实测确认（2026-11-13）：订阅 token 在 `wiki/index/vector/v5/index.db` 中可被检索命中。
索引库虽未被 git 跟踪、且 nginx 已对 `/wiki/` 返回 404，但检索工具能读出内容，属残留泄露面。

**补丁内容**：新增 `SENSITIVE_FILES`（按 basename 精确匹配）与
`SENSITIVE_PATH_PATTERNS`（按路径片段匹配）两张黑名单，在文件循环中跳过。

## 应用方法

```bash
cd /root/wiki-knowledge-graph
patch -p1 < /www/wwwroot/aiapi.yiqit.top/docs/patches/wiki-indexer-sensitive-files.diff
node --check vector.js          # 语法校验
systemctl restart wiki-web.service
```

然后在任意项目执行一次 `kb_index`，用 `removed` 计数确认敏感文件被剔除。

## 验证

```bash
# 索引中不应再命中凭据（把 <token> 换成实际值；不要在命令行留历史时改用变量或 heredoc）
grep -c "<订阅token>" /www/wwwroot/aiapi.yiqit.top/wiki/index/vector/v5/index.db

# 或查索引里是否还有这两个文件
python3 - <<'EOF'
import sqlite3
c = sqlite3.connect('file:/www/wwwroot/aiapi.yiqit.top/wiki/index/vector/v5/index.db?mode=ro', uri=True)
print(list(c.execute("SELECT DISTINCT path FROM chunks WHERE path LIKE '%sub_url%' "
                     "OR path LIKE '%proxy/config%'")))
EOF
```

预期：命中 0、查询结果为空列表。

## 已执行记录

- 2026-11-13：补丁已应用，`wiki-web.service` 已重启，索引重建后 `removed: 3`，
  token 与节点密码检索命中归零，其余文件正常索引。

## 注意

- 该黑名单按 basename 排除 `config.yaml` / `config.yml`，会**同时跳过其他项目中**
  同名的普通配置文件。这是安全优先的取舍：这类文件常含密钥，宁可少索引。
- 若上游 Wiki MCP 更新覆盖了 `vector.js`，需重新应用本补丁。
