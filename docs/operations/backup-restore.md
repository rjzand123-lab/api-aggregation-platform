# 备份、恢复与验证

> 对应阶段 1 任务 12（备份与恢复验证）与实施计划第十四章。原则：**不能只做备份而不验证能否恢复**；任何恢复/验证脚本默认只读，破坏性操作必须显式传参并人工确认。
> 配套脚本：[scripts/check-backup.sh](../../scripts/check-backup.sh)。默认只读检查；`--backup` 显式全量备份并校验；`--restore-test` 仅恢复到独立 `*_restore_test` 库并比对，不 DROP 任何库。

## 1. 备份对象与优先级

| 对象 | 位置 | 重要性 | 说明 |
|---|---|---|---|
| MySQL 业务库 | `common/config.json` 的 `db` 节指向的库 | 最高 | 业务、余额/流水、订单/退款、请求日志、配置、迁移记录全部在此库 |
| MySQL binlog | MySQL 数据目录（由 DBA 配置） | 最高（PITR） | 全量备份 + binlog 才能恢复到任意时间点；全量备份完成后必须记录 binlog 位点 |
| 加密主密钥 | `.keys/enc.key`（600，目录 700） | 最高 | 上游密钥/凭据字段的 AES-256-GCM 主密钥；**丢失后库中密文永久不可解密** |
| 站点配置 | `common/config.json`（600） | 最高 | 数据库/Redis/代理/时区等连接参数；丢失后需重建且可能连错库 |
| 应用版本与迁移记录 | git 提交 + `bin/aiapigo` + 库内 `schema_migrations`/`settings` | 高 | 用于回滚到对应版本并判断数据库迁移状态 |
| Redis | `redis.prefix` 下键 | 低（非权威） | 只存缓存/限流/短期协调；丢失后由 MySQL 与请求重新构建，不作为唯一财务数据源 |
| 发布产物/文档/知识库 | git 仓库、`wiki/`（MCP 维护）、`docs/` | 中 | 随仓库版本管理；`bin/aiapigo` 与源码同版本提交 |

> 敏感文件（`common/config.json`、`.keys/enc.key`）已被 `.gitignore` 排除，**禁止提交到 git**；备份时必须与数据库一起归档并加密存放。

## 2. 备份前只读检查

```bash
bash scripts/check-backup.sh
```

脚本默认只做只读检查并打印步骤，不执行任何数据库写入：

- 检查 `common/config.json` 与 `.keys/enc.key` 是否存在、权限是否为 `600`、`.keys/` 是否为 `700`；
- 读取 `db.name`/连接参数（密码只写入临时 `0600 --defaults-extra-file`，不打印、不进命令行参数）；
- 检查 `mysql`/`mysqldump`/`gzip`/`sha256sum` 是否可用；
- 只读查询 `log_bin`、`binlog_format`、`server_id`，提示是否满足时间点恢复条件。

**当前环境实测（2026-12-25）**：`log_bin=ON`，`binlog_format=MIXED`。脚本会告警不是 `ROW`；做 PITR 前请与 DBA 确认 binlog 格式/回放兼容性，生产变更 binlog 格式需评估影响并走变更流程（本文不自动修改 MySQL 配置）。

## 3. MySQL 全量 + binlog 方案

### 3.1 全量备份

显式执行（写文件，不删除旧备份）：

```bash
bash scripts/check-backup.sh --backup /www/backup/api.yiqion.cn
```

脚本行为：读取 `common/config.json` → `mysqldump --single-transaction --quick --routines --triggers --events --hex-blob --default-character-set=utf8mb4` → 临时文件大小校验 → `gzip` 并 `gzip -t` 校验 → 写入 `<库名>-<UTC时间>.sql.gz`（600）→ 生成 `.sha256` → 尝试记录 `SHOW MASTER STATUS`（或 MySQL 8.4+ 的 `SHOW BINARY LOG STATUS`）到 `.binlog.txt`。拒绝写入站点公开目录（`static/`、`user/`、`yqapi/`），建议目录 `/www/backup/<站点>/`（Web 根之外）。

手工等价流程（供 DBA/面板任务使用）：

```bash
umask 077
CNF="$(mktemp)"; chmod 600 "$CNF"   # 写入 [client] host/port/user/password（勿回显）
mysqldump --defaults-extra-file="$CNF" --single-transaction --quick \
  --routines --triggers --events --hex-blob --default-character-set=utf8mb4 \
  <db.name> | gzip > /www/backup/api.yiqion.cn/<db.name>-$(date -u +%Y%m%dT%H%M%SZ).sql.gz
gzip -t /www/backup/api.yiqion.cn/*.sql.gz
sha256sum <备份文件> > <备份文件>.sha256
mysql --defaults-extra-file="$CNF" -e "SHOW MASTER STATUS" > <备份文件>.binlog.txt
```

- **频率与保留**：至少每日一次全量 + binlog 持续归档；保留策略按业务要求（建议周/月多代 + 异地/加密副本）。脚本**不自动删除旧备份**，由运维按策略清理。
- **一致性**：`--single-transaction` 对 InnoDB 提供一致性快照；`--quick` 避免大表内存膨胀；`--routines --triggers --events` 保留库内对象；`--hex-blob` 保证二进制安全。
- **校验**：至少 `gzip -t` + 文件大小非零 + sha256 记录；定期做恢复演练（见第 6 节）。

### 3.2 binlog 与时间点恢复（PITR）

- 前提：`log_bin=ON`；binlog 文件需持续归档到与全量备份相同的安全存储，**在全量备份链保留期内不得清理**。
- 恢复逻辑：先恢复最近一份全量备份，再按全量备份记录的 binlog 位点回放后续 binlog 到故障前/指定时间点。
- 回放前先确认 binlog 格式（当前 `MIXED`，需确认与恢复方式兼容）与 GTID/位点模式；回放命令示例（由 DBA 在隔离库先演练）：

```bash
mysqlbinlog --start-position=<binlog_pos> --start-datetime='...' --stop-datetime='...' \
  <binlog 文件...> | mysql --defaults-extra-file="$CNF" <目标库>
```

- 故障切换后若沿用旧 binlog 链，需记录新的全量基线，避免恢复链断裂。

## 4. 配置与加密密钥备份

- 备份文件：`common/config.json`、`.keys/enc.key`（以及 `.keys/` 目录结构；当前目录内只需 `enc.key`，权限 700/600）。
- 方式：与 MySQL 备份**同一批次**采集（避免库更新、配置/密钥未更新的不一致），统一权限 600、加密后放 Web 根之外/异地；备份介质访问权限按密钥管理要求控制。
- 完整性：记录 sha256 并在恢复前比对；不要打印/粘贴密钥内容到聊天、工单或日志。
- 恢复校验：恢复后确认属主 `www:www`、文件权限 `600`、`.keys/` 目录 `700`，且应用能解密既有的上游密钥（通过业务读取验证，不输出明文）。
- 轮换注意：更换 `enc.key` 必须重加密全部密文并重新备份，旧密钥保留到确认新备份可用；不要直接覆盖导致不可逆。

## 5. 恢复流程

> 先确认故障类型与恢复目标；**禁止在生产库上盲目覆盖**。可在独立库先演练（第 6 节），再按人工确认的窗口切换。重启服务由用户在宝塔面板手动执行，本流程不自动重启。

### 5.1 准备

1. 记录当前应用构建身份与数据库版本（若服务仍可访问：`curl -s 'http://127.0.0.1:23188/api/admin?route=version'`；库可用时查 `SELECT MAX(version) FROM schema_migrations`、`SELECT svalue FROM settings WHERE skey='schema_migration_version'`）。
2. 备份当前现场（即使怀疑已损坏：当前库、当前 `config.json`/`enc.key` 另存一份），防止回退无路。
3. 校验备份：`gzip -t`、`sha256sum -c`（或与记录的哈希比对）、确认 binlog 链完整；确认 `config.json` 与 `enc.key` 配套（来自同一时间点）。

### 5.2 恢复数据库

1. 停止写入/停止应用（宝塔面板手动停止项目，或维护窗口内由运维确认）。
2. 恢复全量备份到目标库（推荐先恢复到新库验证后再切换；原地覆盖前确保已有当前库备份）：

   ```bash
   gzip -dc <备份.sql.gz> | mysql --defaults-extra-file="$CNF" <目标库>
   ```

3. 需要时间点恢复时，按第 3.2 节回放 binlog 到指定时间点；回放完成后确认无回放错误。
4. 若 `db.name` 切换到了新库，同步更新 `common/config.json`（600，属主 `www:www`），保持配置与恢复目标一致。

### 5.3 恢复配置与密钥

1. 将 `common/config.json` 放回 `$ROOT/common/config.json`，属主 `www:www`、权限 `600`。
2. 将 `enc.key` 放回 `$ROOT/.keys/enc.key`，目录 `700`、文件 `www:www` `600`。
3. 核对配置中的库名/Redis/代理/时区与恢复目标一致；核对文件哈希与备份清单一致。

### 5.4 启动与校验

1. 由用户在宝塔面板启动项目；观察启动日志（迁移执行、失败项、Redis/DB 连接）。
2. 按第 7 节验证清单逐项检查；异常未闭环前不切回流量。

## 6. 恢复验证（必须定期演练）

### 6.1 数据库层验证（`--restore-test`，不碰生产库）

```bash
# 只恢复到独立库；库名必须以 _restore_test 结尾且 != 生产库
bash scripts/check-backup.sh --restore-test <db.name>_restore_test --dump-file /www/backup/api.yiqion.cn/<备份.sql.gz>
```

脚本行为：

- 先 `gzip -t` 校验备份；验证目标库名安全（正则 `[A-Za-z0-9_]+`、必须 `*_restore_test`、不等于生产库）；
- 目标库不存在则创建；已存在且非空则**拒绝覆盖**（不 DROP）；
- 导入备份到独立库；比对生产/恢复库的表数量以及 `users`、`api_sources`、`source_keys`、`settings` 行数；
- 不一致返回非零并保留现场；一致则输出通过提示（验证库不自动删除，确认后由人工 `DROP DATABASE`）。
- 该模式只读生产库（`information_schema`/`COUNT(*)`），不修改生产数据。

### 6.2 应用层验证（在隔离环境/维护窗口）

1. 用独立库+测试配置启动一份**非生产实例**（专属端口，不占 80/已占用端口；不重启生产服务）。
2. 按第 7 节关键项验证：`/healthz`、`version`、管理员登录、模型列表、一次测试调用（如可）、密钥解密与余额/订单表读取、`request_logs.request_id`。
3. 记录演练结果（备份文件名、sha256、恢复库名、耗时、表/行数对比、发现的问题与修复）；超过约一个周期未验证的备份不能视为可用。

## 7. 恢复后验证清单

| # | 检查项 | 命令/判据 | 通过标准 |
|---|---|---|---|
| 1 | 敏感文件权限与属主 | `stat -c '%a %U:%G %n' common/config.json .keys .keys/enc.key` | config 600、enc.key 600、`.keys` 700、属主 `www:www` |
| 2 | 备份完整性 | `sha256sum -c` / `gzip -t` | 哈希一致、gzip 校验通过 |
| 3 | 健康检查 | `curl -s http://127.0.0.1:23188/healthz` | `ok=true`、`db=true`、`redis=true`、`config_stale=false` |
| 4 | 构建身份 | `curl -s 'http://127.0.0.1:23188/api/admin?route=version'` | `build.commit`/`build.time` 与预期发布一致，`stale=false` |
| 5 | 表与迁移版本 | `SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='<db>';`、`SELECT MAX(version) FROM schema_migrations;`、`SELECT svalue FROM settings WHERE skey='schema_migration_version';` | 表数量与源库备份一致；迁移版本记录存在且与预期一致，启动日志无迁移失败项 |
| 6 | 关键业务行数 | 对比 `users`、`api_sources`、`source_keys`、`balance_audit_logs`、`pay_orders`、`pay_deliver_records`、`products` 等 | 与备份时一致；支付/退款/账本无丢失或重复结算 |
| 7 | 密钥可解密 | 管理员查看渠道/密钥（仅掩码）或触发一次只读取用；**不要输出明文** | 上游凭据可被正常读取/调用；无解密失败日志 |
| 8 | Redis 状态 | 健康检查、清理陈旧缓存（按 `redis.prefix`）；观察限流/会话 | 缓存可重建；无财务正确性依赖 Redis；管理员/用户会话在重启后重新登录 |
| 9 | 登录与权限 | 管理员登录、用户登录（如启用）、CSRF 流程 | 登录成功；未授权访问仍被拒绝；自用模式隐藏路由 404 形状不变 |
| 10 | 数据面 | `GET /v1/models`（API Key）、按需发起一次测试 `/v1/chat/completions` | 返回正常协议结构；失败有统一错误码与脱敏文案 |
| 11 | 日志与 Request ID | 查看响应头 `X-Request-Id`、服务日志 `request_id=`、`request_logs.request_id` | 同一次请求可串联；日志无密钥明文 |
| 12 | 配置漂移 | `/healthz` 的 `config_stale`；修改配置后提示重启 | 恢复后 `config_stale=false`；运行期改配置不改写进程内值 |
| 13 | 后台任务 | 观察启动日志/定时任务是否正常领取与执行 | 无重复执行导致的重复扣费/重复发货；无持续报错 |

> 验证用 SQL/命令请使用 `--defaults-extra-file` 临时文件，不把密码放进命令行或脚本明文。

## 8. 不同故障场景的恢复入口

| 故障 | 恢复思路 | 注意 |
|---|---|---|
| 应用故障/错误升级 | 回退到上一版 `bin/aiapigo`（与对应源码提交一致）并重启；若新版本已迁移结构，旧代码不得因新表/新列报错（迁移只增不改） | 由用户在宝塔面板重启；不要自动重启 |
| 数据库故障/损坏 | 全量备份 + binlog 恢复到新库/指定时间点；切换 `db.name` 或原地恢复 | 先备份现场；回放验证后再切流量 |
| Redis 故障 | 重启/清空缓存，按需重建；服务依赖 MySQL 恢复必要状态 | Redis 不是唯一财务数据源；清理键前确认 `redis.prefix` |
| 上游故障 | 调度冷却/备源/密钥轮询自动处理；检查日志与 `relay_account_state` | 不修改计费/余额数据来"补偿" |
| 机器故障 | 新机器部署同版本 `bin/aiapigo` + 配置 + `.keys/enc.key` + 恢复数据库 | 校验二进制/提交/配置/密钥配套 |
| 数据损坏/人为误操作 | 隔离受影响范围，按备份时间点恢复；涉及账务时人工核对流水与订单 | 禁止未经批准改生产数据 |
| 错误升级/版本不兼容 | 按 [../architecture/version-compat.md](../architecture/version-compat.md) 的 N-1 约定回退；结构变更只增不改 | 重大变更需走 ADR 与迁移窗口 |

## 9. 禁止事项

- 禁止只备份不验证；禁止用未经验证的备份做生产恢复。
- 禁止把 `common/config.json`、`.keys/enc.key` 或其内容提交到 git、贴到聊天/日志/工单。
- 禁止在脚本默认模式或未显式传参时对生产库执行写入、DROP、覆盖恢复。
- 禁止把备份写到 `static/`、`user/`、`yqapi/` 等可公开访问目录或世界可读权限。
- 禁止恢复后跳过第 7 节清单直接放流量；异常未闭环必须记录并修复。
