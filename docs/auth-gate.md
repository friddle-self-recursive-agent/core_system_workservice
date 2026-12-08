# auth-gate —— 统一认证闸（#347/#325）启用配置与验收判据

## 语义（现状已实现，本文是部署启用口径）

`internal/apiserver/middleware_auth.go` 的 `withAuthGate` 是全站统一认证闸：**任一认证源在册
即读写同闸**——非豁免路径未认证一律 401（API `/v1/*` 回 JSON
`{"error":"unauthorized",...}`；HTML 页面 GET 302 → `/#/login?next=<path>`）。

### 认证源（任一在册 = 闸启用 `authGate:true`）

| 认证源 | 配置面 |
|---|---|
| builtin env-token | 环境变量 `CORE_SYSTEM_AUTH_TOKEN=<t>` |
| 显式强开（无 token 亦 fail-closed 401） | 环境变量 `CORE_SYSTEM_AUTH_REQUIRED=1`（或 `true`/`yes`） |
| mTLS client-cert | 装配层 client-cert CA 在册（#269） |
| Authentik SSO | User.spec.auth.idp 声明在册 |
| usersys 登录凭据 | User.spec.auth.tokenRefs 声明在册 |

**全部缺席 = 单机免鉴权模式**（内网裸奔，启动 stderr 大字提示）——这是 #325 用户裁决 FINAL
的零配置缺省，多用户/集群部署必须显式启用。

### 豁免清单（`authPublicExemptions`，Test325ExemptionListLocked 锁定）

`/healthz`、`/static/`、`/`、`/console`、`/v1/auth/status`、`/v1/auth/login`、
`/v1/auth/login-url`、`/v1/auth/callback`、`POST /v1/users/login`。白屏是硬红线：新增静态
前缀必须补进清单+测试。

## 部署启用（#347 验收口径：匿名访问敏感读取面一律 401）

多用户部署（如 fio 集群 mariadbN）cored args 必须携带至少一个认证源，最小配置：

```
CORE_SYSTEM_AUTH_REQUIRED=1        # 或配 CORE_SYSTEM_AUTH_TOKEN=<t>（同时具备登录凭证）
```

**验收 probe（零侵入）**：`GET /v1/auth/status` 回包 `authGate` 字段即闸态——
`authGate:false` = 闸未启用（匿名读面可达是配置缺口，不是代码缺口）；`authGate:true`
后匿名 `GET /v1/workflows/runs`、`/v1/objects/...`、`/v1/design-docs/...` 应一律 401。
错误脱敏（DB 表列名/git 路径不透出）已随 #347 落地并有回归锚测
（`internal/apiserver/issue347_auth_sanitize_test.go`）。
