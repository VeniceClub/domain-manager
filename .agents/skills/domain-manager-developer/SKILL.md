---
name: domain-manager-developer
description: Continue development and safely maintain the user's Domain Manager (域名管理系统) Go + Vue + MySQL project. Use when adding features, fixing bugs, changing domain synchronization, expiration filters, Cloudflare automatic purchase, registrar credentials, generated domain rules, permissions, Telegram reminders, SQL migrations, UI, Docker deployment, Git releases, or investigating this system's logs. Applies to this project, not unrelated domain or DNS products.
---

# Domain Manager 开发规范

## 开始前

- 定位实际项目根目录（含 backend/go.mod、frontend/package.json、docker-compose.yml），检查 Git 状态与当前版本、README.md、AGENTS.md 和相关源码。以当前仓库为事实来源；不要把旧版本说明当作最新实现。
- 如果没有源码，要求用户提供仓库或源码包；不要凭记忆重建系统。遵循用户本次明确需求，保留已实现功能、数据和浅色绿色管理后台风格。
- 优先阅读 [业务边界与源码导航](references/project.md)，按变更范围定位实际路由、SQL、Vue 页面和测试。先复现再修复；只改必要文件，不重写无关模块，不覆盖用户尚未提交的改动。

## 实现原则

- 后端授权是最终边界：新增/修改路由检查登录、角色、菜单和写权限，前端菜单及路由守卫同步更新。不能靠隐藏按钮保护 API。
- 数据库变更同时覆盖新装 schema 和旧版幂等迁移，保持旧记录可读、现有字段含义和密钥不变。使用参数化 SQL 与必要事务；删除前先给精确 SELECT 预览、备份和事务方案，未明确确认不动生产数据库。
- 购买属于实际资金操作。保持真实购买默认关闭，模拟/查询任务不得触发真实注册。不得绕过全局开关、账号授权、单价上限、预算、日额度、任务归属、历史过滤与待核实订单；不自动重试注册 POST，不自动切换支付账号。
- 同步保留账号归属、备注和正常/废弃状态。默认每天 00:00（系统时区）；过期超过一年的注册商响应过滤遵循当前代码和 README，未知过期时间继续同步，不自动删除旧数据库记录。核对跨账号冲突、时区、边界日期、分页、单条失败和任务统计。
- Telegram 仅提醒正常使用域名，废弃不提醒，保留去重；无证实的 API 能力不新增手动续费入口。第三方 API 有变化时查官方文档，不从猜测拼写接口、权限或请求字段。
- 不将真实密钥、密码、Token、数据库备份、客户域名清单或 .env 写入 Git、测试、日志、截图或发布包。保留生产 ENCRYPTION_KEY；不对正式库运行演示或破坏性测试。

## 验证与交付

1. 按改动增加回归测试（特别是同步日期边界、权限矩阵、购买幂等与预算）。优先执行仓库 scripts/check.sh；若没有该脚本，执行 backend 的 go test ./...、go vet ./...、go build 以及 frontend 的 npm ci、npm run build。检查部署脚本语法，具备 Docker 时校验 Compose 并在隔离环境验证。
2. 涉及 MySQL 的集成测试使用可销毁数据库，第三方 API 用 mock；UI 变更检查登录、相关菜单/子页和未授权状态。不能运行的检查在交付时明确注明，不能宣称已验证实际付费 API。
3. 仅用户要求发布版本时更新版本关联文件（package.json、package-lock.json、README、发布记录及相关可见版本）、维护升级指导，保留 .env、数据库卷和备份；禁止默认 docker compose down -v。
4. 查看最终 git diff 和 git status，说明变更、测试证据、迁移/升级风险及尚未验证事项。用户要求发布包时用干净跟踪文件构建；用户明确给出远端并要求推送时才推送项目。不要默认 force push，不自动在生产环境运行变更。
