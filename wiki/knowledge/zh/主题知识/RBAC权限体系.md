---
basis: 源码逐行核对（2026-12-26）
kind: business_term
name: 后台 RBAC 权限体系
status: pending_verification
source_files:
    - internal/app/rbac.go
    - internal/app/rbac_seed.go
    - internal/app/migrate_rbac.go
    - internal/httpsrv/adminperm.go
    - internal/httpsrv/adminrbac.go
---

## 阶段 7：后台 RBAC 权限体系（`internal/app/rbac.go` + `internal/httpsrv/admin*.go`）

2026-12-26 阶段 7 落地。管理端路由按 `<模块>:<动作>` 权限点鉴权；`admins.role_id IS NULL` 视为超管（兼容存量管理员），`super_admin` 持 `'*'` 通配（`AdminPermAll`）。

### 权限点与角色

- `AdminPermissionCodes`（`internal/app/rbac.go`）：权限点白名单唯一权威，按模块分组（`users:*`、`keys:*`、`sources:*`、`models:*`、`settings:*`、`finance:*`、`orders:*`、`refunds:*`、`audit:*`、`risk:*`、`admin:*`、`dispatch:*`、`context:*`、`relay:*`、`content:*`、`products:*`、`contrib:*`、`tickets:*`）。权限判定只认白名单 + `'*'` 通配，脏值不放行。
- `PermForRoute(route, ro)`：路由名按**最长前缀**归到模块组（`permRouteGroups`），`ro=true` 推导 `:read`，其余 `:write`；显式 `adminRoute.perm` 优先。
- `AdminHasPerm(adminID, perm)`：服务端唯一判定入口——`role_id NULL` 视为超管；含 `'*'` 或精确匹配放行；空 perm、缺行、DB 错误一律拒绝（fail closed）。
- 角色管理服务：`AdminRoleList` / `AdminRoleCreate` / `AdminRoleUpdate` / `AdminRoleDelete` / `AdminAssignRole`；`normalizePermList` 去重 + 白名单校验，`'*'` 仅允许 `super_admin`；`AdminAssignRole` 拒绝降级最后一个超管。
- 内置角色种子（`internal/app/rbac_seed.go`）：`super_admin` / `operator` / `finance` / `readonly`，`EnsureBuiltinRoles` 幂等 upsert（已存在且已有权限时不覆盖）。

### 表与迁移

- `internal/app/migrate_rbac.go`：`admin_roles`（`code` 唯一）、`admin_role_permissions`（主键 `(role_id, perm)`）；`admins.role_id` 补列（`DEFAULT NULL`，NULL=超管）。

### 管理端接入

- `internal/httpsrv/adminperm.go`：`adminPermForRoute` 取生效权限点；`assertAdminPerms` 启动自检（每条非公开路由必须可推导权限点，否则 panic）；`requireAdminPerm` 无权限回 403 文案「无权限」；`adminSelfServedRoutes`（`logout`/`me`/`admin_pass_change`）不走 RBAC，但仍在会话 + `adminAlive` 之后。
- `internal/httpsrv/adminrbac.go`：路由 `admin_role_list` / `admin_perm_list` / `admin_role_create` / `admin_role_update` / `admin_role_delete` / `admin_admin_list` / `admin_role_assign`，路由层标 `admin:manage`，入口再判 `adminRoleManage`（`'*'` 或显式 `admin:manage`，纵深防御）。

```mermaid
flowchart LR
    A[管理端请求] --> B[currentSession + adminAlive]
    B --> C[requireAdminPerm]
    C --> D{adminSelfServedRoute?}
    D -->|是| OK[放行]
    D -->|否| E[adminPermForRoute]
    E --> F[app.AdminHasPerm]
    F -->|role_id NULL / '*' / 命中| OK
    F -->|缺行/空权限/DB 错| DENY[403 无权限]
```

源码：[rbac.go](file://internal/app/rbac.go)、[rbac_seed.go](file://internal/app/rbac_seed.go)、[migrate_rbac.go](file://internal/app/migrate_rbac.go)、[adminperm.go](file://internal/httpsrv/adminperm.go)、[adminrbac.go](file://internal/httpsrv/adminrbac.go)
