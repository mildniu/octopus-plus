# Octopus Plus 维护指南

本仓库从 [Hureru/octopus](https://github.com/Hureru/octopus) 分出，最初基于 v0.8.48（dff2995）。保留原项目许可证、Go 模块名和程序名。仓库名用于区分维护版本。

- `dev` 跟踪 Hureru 的同名分支，只接收上游提交。
- `custom` 保存本项目的长期修复。新功能分支从这里创建，合并请求的目标选本仓库的 `custom`。
- 当前修复覆盖对话协议兼容、渠道短期降级、日志压缩、统计写入恢复、模型发现、密钥轮换和手动映射保留。原生工具的可用性仍取决于上游实际能力。

换主机继续开发时，先按下文克隆仓库，再看[下次优化计划](ROADMAP.md)。每项都列出了复现场景、代码位置和验收条件。

## 首次克隆

```bash
git clone -b custom https://github.com/mildniu/octopus-plus.git
cd octopus-plus
git remote add upstream https://github.com/Hureru/octopus.git
git remote set-url --push upstream DISABLED
git config remote.pushDefault origin
```

## 审核上游更新

在工作区干净时执行。先检查上游新增提交，确认需要更新再创建集成分支。

```bash
git fetch upstream --tags
git switch custom
git pull --ff-only origin custom
git log --oneline HEAD..upstream/dev
git switch -c "sync/upstream-$(git rev-parse --short upstream/dev)"
git merge --no-ff upstream/dev
```

如果只需要一个独立修复，可以在新的功能分支上使用 `git cherry-pick -x <commit>`。合并冲突时逐个核对本地改动，想放弃本次合并可以用 `git merge --abort`。测试通过后执行 `git push -u origin HEAD`，把集成分支合入本仓库的 `custom`。完整同步应保留合并历史，便于下次 Git 判断已合并的提交。

## 回归测试

在安装了 Go、Node.js、pnpm、Python 3 和 Linux 网络命名空间工具的环境中执行。回归脚本只连接独立命名空间里的回环地址，使用模拟上游和临时数据库。

```bash
set -e
(cd web && pnpm install --frozen-lockfile && pnpm build)
mkdir -p static/out
cp -R web/out/. static/out/
go test -tags jsoniter -count=1 ./...
work=$(mktemp -d)
CGO_ENABLED=0 go build -tags jsoniter -o "$work/octopus" .
for suite in discovery sync matrix native log-storage; do
  bash "scripts/regression/$suite.sh" "$work/octopus"
done
```

## 构建和发布

默认分支为 `custom`。普通提交和合并请求运行 CI。手动运行 [Octopus Plus release](https://github.com/mildniu/octopus-plus/actions/workflows/release.yaml) 可验证前端、Go 测试及八种平台的 ZIP，手动运行不会发布。

发布时在已测试的 custom 提交上推送独立的版本标签，格式为 `v主版本.次版本.修订号-plus.构建序号`。例如，基于 v0.8.48 的第一版使用 `v0.8.48-plus.1`，第二版使用 `v0.8.48-plus.2`。只推送本次标签，避免将同步上游得到的其他标签一起推送。

```bash
git switch custom
git pull --ff-only origin custom
git tag v0.8.48-plus.2
git push origin refs/tags/v0.8.48-plus.2
```

[正式发布页](https://github.com/mildniu/octopus-plus/releases) 提供八个 ZIP 和 SHA256SUMS。测试与构建全部通过后，工作流使用仓库的 GITHUB_TOKEN 发布安装包，再将 Debian 和 Alpine 镜像推送到 ghcr.io/mildniu/octopus-plus。镜像使用版本号及 latest 标签，Alpine 版本在标签末尾加 -alpine。首次发布后请核对 GHCR 包的访问权限。

程序内更新检查本仓库的 latest 正式版，只接受 Plus 标签。更新器通过 GitHub Releases API 获取当前平台的安装包 ID、大小和 SHA-256，校验后替换程序。升级前应单独备份数据库和当前程序。仍使用旧更新地址的实例需要首次手动替换程序。Docker 部署应拉取新镜像并重建容器。

同步上游后，重点检查 internal/conf/version.go、internal/update、web/src/lib/info.ts 和 .github/workflows，保留本仓库地址和标签策略。不要重新引入按上游标签强推 master 的工作流。

## SQLite 日志正文去重

启用历史日志并将保存天数设为 0，可以关闭按时间自动清理。手动清空仍会删除记录。请妥善保护数据库和备份，正文可能包含代码、密钥和附件。自动 WebDAV 备份不含历史日志。永久保留不会补回已过期、写入队列丢弃或客户端未发送的内容。

新版自动对新写入的 SQLite 请求和响应正文去重。每条日志各自保存正文的 SHA-256 和有序块 ID 列表，共享块位于同一数据库的 `relay_log_blocks` 表。相同片段可以被多条日志引用，同一条消息在不同位置的出现顺序也会保留。列表仍逐次显示请求，详情、正文搜索和 ZIP 导出读取还原后的正文。旧的明文和 gzip 记录可直接读取。MySQL 和 PostgreSQL 继续使用原来的存储方式。

### 迁移与检查

先用 SQLite 在线备份接口保存一致的数据库副本。在副本上演练后，使用支持新格式的二进制启动服务，再对现有 SQLite 文件运行以下命令。CLI 直接打开指定文件，不启动 HTTP 或定时任务。

```bash
./octopus log-storage migrate data/data.db --pause 20ms
./octopus log-storage verify data/data.db
sqlite3 -readonly data/data.db 'PRAGMA quick_check;'
```

迁移每次只改一条日志，提交前读回并比较原文。中断后可重新运行，已经迁移的正文会校验并跳过。遇到校验错误会停止并输出记录 ID，当前事务回滚。请检查备份、磁盘和数据库完整性。避免同时运行多个迁移。迁移过程中会产生额外的写入和 WAL 流量，建议在低峰期操作。

通过 `PRAGMA page_count`、`PRAGMA freelist_count` 和 `PRAGMA page_size` 区分文件大小和实际占用。释放的空间留给 SQLite 复用。完整数据库备份须包含共享块表，单独复制日志表无法还原正文。

### 降级到旧版

先暂停写入，保留当前完整版备份并预留足够的磁盘空间。用支持去重的新二进制将共享块还原为旧格式，再切换到旧版。不要直接用旧版读取共享块引用。恢复旧的数据库快照会丢失快照之后新增的请求和配置。

```bash
./octopus log-storage restore data/data.db
./octopus log-storage verify data/data.db
sqlite3 -readonly data/data.db 'SELECT count(*) FROM relay_log_blocks;'
```

正常恢复后块表为空。原有配置及请求统计保持不变。

## 模型统计与旧站历史导入

升级时迁移 019 仅从现有日志的摘要字段回填一次。此后日志与模型小时汇总在同一事务中写入，图表只读汇总表。模型统计独立于首页统计，日志已过期的时段可能缺失。导出时需包含统计数据，单独恢复日志不会重复累加模型汇总。

若另有旧站 SQLite 的 `model_hourly` 表，先备份两个数据库，再选一个与旧站逐模型请求数、Token、耗时和首字记录一致的完整小时作为分界。新库负责该小时及以后，旧站只补更早的小时。以下示例中的时间需要按实际重叠范围调整。

```bash
python3 scripts/import-model-usage.py /path/to/stats.db /path/to/data.db --before 2026-12-27T23:00:00+08:00
```

默认只读预检。确认边界、影响范围和备份后，追加 `--apply` 执行事务导入。导入后脚本会逐行核对，再次预检应显示 0 行待更新。旧站早期缺少可计费输入明细，按原始输入汇总保留，不再叠加缓存。
