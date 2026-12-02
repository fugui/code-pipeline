# 验证、静态检查与现网发布指南 (`01-verification-and-deployment-guide`)

本文档规定 `code-pipeline` 在各个重构 Milestone（M1 ~ M6）验收时必须执行的隔离数据库测试方法、全量静态检查命令及现网发布核查规范。

---

## 1. 隔离 PostgreSQL 单元测试规范（`TEST_DB_DSN`）

`code-pipeline` 的数据库与 Handler 集成测试使用 `code-common/backend/testdb.SetupIsolatedDB(t, ...)`，每个用例会创建独立一次性临时库并在 `t.Cleanup` 中自动销毁。

### 安全熔断规则
- `TEST_DB_DSN` 中的库名**仅允许** `postgres`（管理库）或以 `_test` 结尾的专用测试库名（如 `code_shield_test`）。
- **严禁将 `TEST_DB_DSN` 指向生产库或共享业务库（如 `code_shield`）**，`testdb` 会直接触发 `t.Fatalf` 熔断阻止执行。

### 标准测试命令
```bash
cd /home/ubuntu/codes/code-pipeline

# 检查本机 PostgreSQL 服务状态
pg_isready

# 在隔离测试库下执行全量测试（包含 go fmt、go vet、Go 单测与前端 npm test）
TEST_DB_DSN='host=127.0.0.1 port=5432 user=postgres dbname=postgres sslmode=disable' make test

# 验证不存在任何被静默 SKIP 的测试用例
TEST_DB_DSN='host=127.0.0.1 port=5432 user=postgres dbname=postgres sslmode=disable' \
  go test -v -count=1 ./... | grep -E 'SKIP|FAIL' || echo "ZERO_SKIP_AND_FAIL"
```

---

## 2. 前端门禁与双模构建命令

```bash
cd /home/ubuntu/codes/code-pipeline

# 1. 前端类型检查 + ESLint 零警告检查 + 弹层/z-index 守卫
make lint

# 单独运行弹层规范检查脚本
node ../code-common/scripts/check-overlay-guard.mjs frontend/src

# 2. 全量构建（前端 Vite + Module Federation dist 与 Go 单二进制 embed）
make build
```

> **依赖安装红线**：如 M1 安装 ESLint 等前端依赖，必须使用 `cd frontend && npm install --no-package-lock`，并确认工作区与 `frontend/` 均不存在 `package-lock.json`。

---

## 3. 量化债务扫描核查脚本（M1~M6 对账用）

在 `code-pipeline` 根目录执行以下只读扫描命令，逐项核对 [01-roadmap.md](../04-tasks/01-roadmap.md) 记分卡：

```bash
cd /home/ubuntu/codes/code-pipeline

echo "=== 1. Go gofmt ===" && gofmt -l .
echo "=== 2. Go ignored errors (_ =) ===" && grep -rnE '^\s*_\s*=|,\s*_\s*:?=' --include='*.go' --exclude='*_test.go' . | wc -l
echo "=== 3. Go global database.DB in business layers ===" && grep -rn 'database\.DB' handlers/ services/ repositories/ 2>/dev/null | wc -l
echo "=== 4. Frontend any ===" && grep -rnE ':\s*any\b|as\s+any\b|<any>' frontend/src/ | wc -l
echo "=== 5. Frontend raw fetch ===" && grep -rn '\bfetch(' frontend/src/ | grep -v 'src/api/client.ts' | wc -l
echo "=== 6. Frontend native alert/confirm ===" && grep -rnE '\b(alert|confirm|prompt)\(' frontend/src/ | wc -l
echo "=== 7. Frontend hex colors ===" && grep -rnE '#[0-9a-fA-F]{3,8}\b' frontend/src/ | wc -l
echo "=== 8. Frontend JS hover ===" && grep -rnE 'onMouseEnter|onMouseLeave' frontend/src/ | wc -l
echo "=== 9. Frontend inline style ===" && grep -rn 'style={{' frontend/src/ | wc -l
echo "=== 10. Frontend bare btn ===" && grep -rn 'className="btn"' frontend/src/ | wc -l
```

---

## 4. 现网发布与回滚检查清单

1. **发布前核查**：
   - 确认 `config.yaml` 与现网已有配置完全兼容（若新增可选配置项如 `server.execution_log_dir`，须具备缺省值 `"logs"`，不强制要求修改现网 `config.yaml`）。
   - 确认没有任何代码修改 `users`、`departments`、`architecture_elements`、`repositories`、`sys_audit_logs` 的表结构，且 16 张存量自有表名未被更改。
   - 若启动自检，遵守工作区规则：严禁遗留后台临时端口或调试进程；浏览器访问仅在必要且被要求时使用 `192.168.56.8`。
2. **分阶段安全回滚**：
   - 由于 M0 ~ M6 按 Milestone 独立验证提交并推送，任意阶段上线若发现非预期契约偏差，可通过对应的上一个 Milestone Commit 直接重新编译二进制回滚（无数据库破坏性 DDL）。
