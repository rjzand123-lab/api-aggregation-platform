# install 包：全新安装

## 两种安装方式

| 方式 | 入口 | 适用场景 |
|---|---|---|
| **Web 向导** | 浏览器访问 `http://<IP>:<端口>/install` | 常规部署（推荐，与历史 PHP 安装器体验一致） |
| 命令行 | `./bin/aiapigo -install -install-db -root <站点根>` | 自动化/脚本化部署 |

## Web 向导流程

按历史 PHP 安装器的思路实现：

```
1. 检测安装锁 install/.installed
   ├─ 已安装 → 302 跳首页，禁止重复安装
   └─ 未安装 → 进入向导

2. 填写数据库信息（主机/端口/库名/账号/密码/Redis/管理员）

3. 环境检查
   - 站点根、install、common 目录可写
   - 加密密钥 .keys/enc.key（缺失则自动生成 32 字节）
   - MySQL 连通性（必需）
   - Redis 连通性（可选，不可用则降级）

4. 用「临时连接」建库
   - 此时目标库还不存在，所以连接**不带库名**
   - 执行 CREATE DATABASE ... utf8mb4

5. 建表（20 张）+ 初始化管理员

6. 生成正式配置 common/config.php（含库名/账号/密码）

7. 写安装锁 install/.installed（最后一步，前面失败可重试）
```

### 未安装时服务如何启动

这是关键设计：首次安装时 `common/config.php` 还不存在，`app.New()` 必然失败。
若在启动时直接 `log.Fatalf`，用户永远进不去安装页面。

因此 `main.go` 在启动时先检测安装状态：

```go
if st := install.Detect(root); !st.Installed {
    runInstallServer(root, addr)   // 只挂安装向导，不初始化 App
    return
}
```

安装向导模式只提供 `/install`、`/healthz` 与「请先安装」兜底，不暴露业务接口。
装完后**需要重启进程**（App 是单例、配置只读一次）。

### 「已安装」的判定（重要）

```go
st.Installed = lockExists || st.ConfigExists
```

**配置存在即视为已安装**。原因：本项目在 PHP 时代就已部署，那时的
`config.php` 由 PHP 安装器生成，**没有 `.installed` 文件**。若只看锁，
升级后重启会误判成「未安装」而进入向导，把生产站点挡在门外。

这条有专门的回归测试：`detect_test.go` 的 `TestDetectLegacySiteIsInstalled`。

## 设计取舍

### DDL 从生产库生成，不手写

`schema_gen.go` 是**生成文件**，内容来自生产库的 `SHOW CREATE TABLE`。

这是硬要求：手写 DDL 必然与实际结构漂移。实测教训——早期手写的
`rate_counters` 猜测为 `(id, bucket, window_start, counter)`，而真实结构是
`(ckey, period, count)`，字段名与主键全错。

重新生成：

```bash
python3 internal/install/gen_schema.py <db_user> <db_pass> <db_name>
```

生成器做三件事：去掉 `AUTO_INCREMENT=NN`、改 `CREATE TABLE` 为
`CREATE TABLE IF NOT EXISTS`、转义成 Go 字符串。

> ⚠️ 换行必须转义成 `\n`（两字符）。曾出现双重转义成 `\\n`，
> 导致 MySQL 收到字面反斜杠加 n 而报 1064 语法错误。

### 只做全新安装，不复制 46 步增量迁移

增量迁移是为「老库升级」服务的，那批老库已升级完毕。继续照搬只会引入
**无法在测试中安全验证**的 DDL 风险（真改生产表结构）。

### 幂等且不破坏数据

- 全部 DDL 用 `CREATE TABLE IF NOT EXISTS`
- 表已存在则跳过，**绝不 DROP**
- 管理员仅在 `admins` 表为空时创建，已有账号不覆盖
- 已有非空的 `install/.migrated` 不覆盖（保护 PHP 迁移版本号）
- 写配置前先备份为 `config.php.bak-<时间戳>`
- `.keys/enc.key` 已存在时不覆盖（覆盖会导致存量密文无法解密）

## 安全要点

| 风险 | 处理 |
|---|---|
| 库名拼进 DDL 造成注入 | `validIdent()` 白名单：只允许字母/数字/下划线 |
| 重复安装覆盖生产配置 | 安装锁拦截，需手动删 `install/.installed` |
| 配置泄露数据库密码 | 文件权限 `0600` |
| 加密密钥泄露 | `.keys/` 权限 `0700`，文件 `0600` |
| 安装页被外部利用 | 仅未安装时存在；已安装直接 302 |

## 验证方式

**结构一致性是唯一判据**，不是「跑起来没报错」：

```bash
# 把表重命名为 zz_bak_*，让安装器从零重建，再逐表 diff 结构
# 本项目实测结果：20 张表全部一致，0 差异
```

单元测试（`install_test.go` + `detect_test.go`）：
- 随机密码必满足业务强度规则（含字母+数字）
- 库名白名单拒绝反引号/分号/非 ASCII
- 每张表 DDL 都是幂等写法、表名不重复
- **历史站点（有 config 无锁）判定为已安装**

## 已知边界

- **不创建数据库用户**：需要 DBA 预先建库并授权，或用有 CREATE 权限的账号
- **不初始化业务数据**：无默认源、无示例密钥、无价格表
- **装完需重启进程**才能进入正式模式
