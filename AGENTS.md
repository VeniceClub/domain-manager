# Domain Manager — repository instructions

- For changes to this project, first read [.agents/skills/domain-manager-developer/SKILL.md](.agents/skills/domain-manager-developer/SKILL.md) and its linked project reference. Follow the current source and README if the reference is outdated.
- Preserve the existing Go + Vue + MySQL architecture, Chinese light-green UI, role/menu permissions, sync and purchase behavior, and Docker Compose deployment.
- Do not run real registrar purchase requests or use production databases for development tests. Never commit secrets, .env or database backups. Keep existing data and encryption keys on upgrades.
- Execute `bash scripts/check.sh` before delivering changes when the toolchain is available. Use isolated integration environments for MySQL and registrar mocks.
- Read [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) for Git, local validation, release, and deployment instructions.
