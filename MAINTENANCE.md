# Octopus Plus 维护指南

本仓库从 [Hureru/octopus](https://github.com/Hureru/octopus) 分出，最初基于 v0.8.48（dff2995）。保留原项目许可证、Go 模块名和程序名。仓库名用于区分维护版本。

- `dev` 跟踪 Hureru 的同名分支，只接收上游提交。
- `custom` 保存本项目的长期修复。新功能分支从这里创建，合并请求的目标选本仓库的 `custom`。
- 当前修复覆盖对话协议兼容、渠道短期降级、日志压缩、统计写入恢复、模型发现、密钥轮换和手动映射保留。原生工具的可用性仍取决于上游实际能力。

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
for suite in discovery sync matrix native; do
  bash "scripts/regression/$suite.sh" "$work/octopus"
done
```

## 升级注意事项

本分支继承了指向 Hureru Releases 的程序内更新器。使用界面的在线升级会有覆盖自定义修复的风险。升级时先合并源码并验证，从通过测试的 `custom` 提交自行构建，保留原二进制和数据库备份。上游的标签工作流也包含从 dev 合并到 master 的逻辑，发布自有版本前应先检查这些工作流。
