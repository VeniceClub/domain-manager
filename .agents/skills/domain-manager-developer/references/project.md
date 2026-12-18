# Domain Manager 项目参考

基线 V1.2.2；以实际检出的源码、新版本 README、测试和数据库迁移为准。项目为 Go 1.24 模块化单体 + Vue 3 / Element Plus / Vite + MySQL 8.4 + Nginx，Docker Compose 单 API worker。默认中文 UI、浅色白灰底和绿色强调色；不制作与其他商业后台完全一致的复制界面。

## 文件导航

| 领域 | 后端 | 前端 |
| --- | --- | --- |
| 登录、会话、用户、审计、路由 | main.go, permissions.go | App.vue, Settings.vue, permissions.js, api.js |
| 域名查询、状态、详情、导出 | domains.go | Domains.vue, Dashboard.vue |
| 注册商账号、密钥、连接测试 | accounts.go, registrar.go | Accounts.vue |
| 同步、调度、提醒 | jobs.go, sync_diagnostics.go, sync_expiry.go, registrar.go | Logs.vue, Settings.vue |
| 候选规则与自动购买 | rules.go, purchase.go, registrar.go | Patterns.vue, Purchase.vue |
| 数据结构和兼容升级 | schema.sql, migrations.go（也检查其他源码中的迁移函数） | — |
| 部署 | docker-compose.yml, .env.example, backend/Dockerfile, frontend/Dockerfile, deploy/nginx.conf, install.sh, upgrade.sh, backup.sh, restore.sh | — |

路径相对于 backend/ 或 frontend/src/。读实际实现确认函数与表名；不要仅凭此表编写 SQL。

## 不应回退的产品行为

- 登录后管理员按用户勾选一级业务菜单；管理员有全部权限；操作用户可在授权模块执行业务操作，只读用户禁止写操作；禁止直接 URL/API 越权。创建购买任务需要最小必要账号与规则选项，不必额外给账号管理和规则菜单权限。角色变更/禁用导致原会话撤销，购买权限丧失暂停该用户待执行任务。
- 多 Cloudflare 账号选择、独立配额、可保存/删除/复制/启停/预览的组合或有界正则规则。任务持久化规则快照并限制候选数；查询历史记录已购买/不可购买等状态；已购买和不可购买默认跳过。查询、演示、实购三者区分；金额使用整数美分；注册结果未知时持久化待核实，阻止重复收费。
- Cloudflare、GoDaddy、Namecheap 的手动及定时同步：新增插入、已有按变化更新，保留本地使用状态和备注。跨账号同名保留原归属，逐项记录原因；IDNA 规范化；单条失败不阻断其它记录。任务状态区分成功、部分成功、失败，显示跳过与失败明细。接口未返回的旧域名不自动删除。
- V1.2.2：按系统时区自然日计算一年前截止日，早于该日才过滤（满一年仍同步；例如 2026-12-18 的截止日是 2025-12-18）。未知到期时间不过滤，本次续期后日期正常更新。历史旧行不被自动删除、不更新最后同步时间、不写入购买历史。回归测试含跨日与闰年边界。
- Telegram 默认每日 09:00，提前 30/15/7/3/1/0 天提醒，可配置；废弃域名继续同步但不提醒；保持提醒去重。无手工续费接口，独立展示自动续费状态。
- 密钥 AES-GCM 加密，数据库以 UTC 保存时间，TZ 默认 Asia/Shanghai。默认 BIND_ADDRESS=127.0.0.1、WEB_PORT=8080、ALLOW_REAL_PURCHASE=false、DEMO_MODE=false、COOKIE_SECURE=false；公网通过 HTTPS 反代并配置 COOKIE_SECURE=true。实际生产配置不作为默认模板提交。
- 三个服务 mysql、api、web 共享内部网络，只有 web 对外映射；MySQL 数据在命名卷，API 单实例负责购买任务，保持 Compose 项目名和 ENCRYPTION_KEY 以便升级。

## 测试与边界

- 单元测试：backend/*_test.go，按实际变更扩展。
- 隔离演示环境用 tests/smoke*.py，阅读脚本要求的环境变量；不得使用生产数据。
- 真实接口联调不等同于注册授权；先 mock、再经明确批准对指定测试账号执行只读验证。API 参考链接见项目 README；检查文档与现有认证权限。
- SQL 排查先用 SHOW CREATE TABLE / INFORMATION_SCHEMA 确认字段名，使用 SELECT COUNT(*) 和样例预览精确条件，避免将“上次同步”误解为所有历史行。
