# Git 与后续开发

本仓库以 V1.2.2 为基线；当前提供源码和初始提交，不包含旧版本的虚构提交历史。建议创建私有远程项目，避免误公开业务代码、客户信息或部署配置。GitHub、GitLab、自建 Git 都可用；GitHub Actions 检查文件是可选的。

## 首次推送

如果取得 Git bundle，优先使用（保留初始提交和 v1.2.2 标签）：

```bash
git clone domain-manager-v1.2.2.bundle domain-manager
cd domain-manager
git remote set-url origin <你的远程仓库SSH或HTTPS地址>
git push -u origin main
git push origin v1.2.2
```

若使用源码 ZIP（不包含 .git），解压后：

```bash
cd domain-manager
git init -b main
git add .
git status
git diff --cached --stat
git commit -m "Initial Domain Manager v1.2.2"
git tag v1.2.2
git remote add origin <你的远程仓库SSH或HTTPS地址>
git push -u origin main
git push origin v1.2.2
```

将示例尖括号整体替换为远程地址，不要照抄。建议创建空仓库（不预先生成 README）；若远程有历史，先拉取并按需合并，禁止盲目强制推送。凭据使用本地 SSH Key 或 Git 凭据管理器，绝不提交凭据文件。若 Git 缺少提交身份，运行 `git config user.name "你的名字"` 和 `git config user.email "你的邮箱"`。

## 日常开发

- 从 main 创建功能分支：`git switch -c feature/功能名`。
- Go 1.24、Node.js 22、npm；安装依赖/检查：`bash scripts/check.sh`。go.mod、go.sum、package-lock.json 均受版本管理。
- 独立数据库开发：先确认环境变量与数据库隔离，参考 `backend/main.go`、`.env.example`。后端 `go run .`（默认 API 8081），前端 `npm ci && npm run dev`；Vite 代理 /api 至本地 8081。不要将真实生产配置用于本地测试。
- 开发时只需阅读仓库内 AGENTS.md 和 `.agents/skills/domain-manager-developer/SKILL.md` 即可了解约定；在支持 Skill 的工具中可以直接调用 `$domain-manager-developer`。
- CI 在 GitHub Push/PR 运行测试、静态检查、构建和 Compose 配置检查，不部署、不发布镜像、不调用付费接口。其他 Git 平台可直接使用相同检查脚本。
- 前后端检查通过后查看 git diff、提交并开 PR；有数据库变更时加入升级/回滚计划。实际购买测试只使用 mock 或独立演示库。

## 服务器部署

首次：`git clone <你的远程仓库地址>`，进入仓库，执行 `bash install.sh`。
升级：先暂停购买任务、备份数据库及安全保存原 .env（特别是 ENCRYPTION_KEY）；在原 Compose 项目目录拉取已审核版本（例如 `git pull --ff-only`），运行 `bash upgrade.sh`。禁止删除数据库卷。具体配置、使用方式、升级前提以根 README 为准。

如果旧服务器不是 Git 工作目录，不要直接在原目录做破坏性 checkout；新建单独克隆，备份后按 README 的保留数据覆盖升级流程处理。

## 版本发布

- 同步更新前端 package.json / package-lock.json、README、CHANGELOG.md 和其他实际显示版本处（例如源码内常量如存在）。保持依赖锁一致。
- 运行检查和相关隔离数据库/Mock/UI 回归；记录未能验证的项目。
- 建议以 `git archive --format=zip --prefix=domain-manager/ -o domain-manager-vX.Y.Z.zip vX.Y.Z` 打包已审核标签；包不含 .git、环境文件、依赖和运行数据。
- 确认实际版本标签后推送，不覆盖已发布标签。
