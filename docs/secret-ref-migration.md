# secret 引用式迁移：cored.env 裸键 → secretstore 单源（issue #402）

R-ENG-22 律五残留收口：`MAGPIE_GATEWAY_KEY` / `GH_TOKEN` 曾以裸环境变量形式存放于
`~/.dsh/cored.env`，与部署侧 secretstore（`--secrets-db`，core-secrets.db）双轨并存。
声明面已全部收口为 `secret:<name>` 引用式取值（与 `internal/repository/credential.go`
的 secret:/env:/vault:/keychain: 前缀闸、`internal/ghcred` 的 secretRef 归一同源），
本页给运维面的迁移步骤。

## 现状对照

| 凭据 | 旧（裸 env，迁移前） | 新（引用式单源） | secretstore 在账名 |
|---|---|---|---|
| magpie 网关 key | `export MAGPIE_GATEWAY_KEY=sk-…`（cored.env） | usageplugin 声明 `tokenRef: secret:llm/magpie-key` | `llm/magpie-key` |
| GitHub token | `export GH_TOKEN=ghp_…`（cored.env） | ghcred `secretRef: secret:cored-gh-token`（兼容期 `env:GH_TOKEN` 降级） | `cored-gh-token` |

## 迁移步骤（运维面）

1. **确认 secretstore 已在账**：值先入账再删裸键（顺序不可反，避免断窗）：
   ```sh
   # secretstore sqlite 侧（cored 启动参数 --secrets-db 指向的库）
   # 可经既有写入口（secretstore.Set）或部署侧脚本写入；此处示意核对：
   sqlite3 ~/.dsh/core-secrets.db 'SELECT name FROM secret;'
   # 须见：llm/magpie-key、cored-gh-token
   ```
2. **cored.env 删裸键**：编辑 `~/.dsh/cored.env`，删除
   `export MAGPIE_GATEWAY_KEY=…` 与 `export GH_TOKEN=…` 两行（双轨即断）。
3. **重启 cored**：启动对账自动核账（cmd/cored reconcileUsageSecret）：
   - `secret:` 引用未命中 → stderr 告警「声明 secret: 的凭据在 secretstore 未命中」；
   - env 残留同名裸键 → stderr 告警「env 残留裸键 MAGPIE_GATEWAY_KEY=双轨告警」。
   两条告警全零 = 迁移完成、单源成立。
4. **验证**：`GET /v1/usage/status` 返回 `"tokenRef": "secret:llm/magpie-key"`
   （不再出现 tokenEnv 键）；gh 链路照常出票即 GH_TOKEN 侧同步收口。

## 红线

- 声明面零明文：任何 `tokenRef` / `secretRef` / `auth.secret.source` 只允许
  `secret:/env:/vault:/keychain:` 前缀引用（写路径闸 `repository.CheckCredentialSource`
  拒绝明文落库）；usageplugin 声明面进一步单源只认 `secret:`。
- 真实值永不进文档面/日志/读面——告警词形只含键名与引用名，不含取到的值。
