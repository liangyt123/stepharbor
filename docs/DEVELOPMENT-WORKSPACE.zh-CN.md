# StepHarbor 多仓库联合开发最佳实践

[English](DEVELOPMENT-WORKSPACE.md)

框架和业务使用同一套工程原则，Git 历史、权限、CI、发布版本及业务数据由各自工程负责。不需要 AI Context Hook，也不新增 Workspace 管理引擎。

仅作为独立依赖使用时，先阅读[团队接入指南](CONSUMER.zh-CN.md)，不需要建立联合工作区。

## 1. 固定框架源码版本

根模块为 `module github.com/liangyt123/stepharbor`，核心与 MCP 模块统一要求 Go 1.25 或更新版本。普通业务依赖可使用 `go get github.com/liangyt123/stepharbor@<version-or-commit>`（替换为包含标准模块路径的可信发布版本或提交）。远程安装仍需在该实际版本上验证，本次迁移不代表已经发布版本。联合开发采用以下源码接入方式。

在工作区父目录中：

```sh
git clone https://github.com/liangyt123/stepharbor.git stepharbor
# 将占位符替换为经过确认的真实提交或 Tag。
git -C stepharbor checkout --detach <framework-revision>
git -C stepharbor rev-parse HEAD
# business/ 是团队已检出的 Go 业务工程。
go work init ./stepharbor ./business
```

已有 go.work 时改用 `go work use ./stepharbor ./business`，不要覆盖原有配置。业务模块使用框架时在 go.mod 声明 `require github.com/liangyt123/stepharbor v0.0.0`；这是本地集成占位版本，不是可下载发布版本。需要 MCP 时执行 `go work use ./stepharbor/plugins/mcp`。

## 2. AI 开发接入

业务根目录 AGENTS.md 保留团队已有规则，并补充最小导航，例如：

```md
StepHarbor 相关开发必须读取 ../stepharbor 对应固定版本的
AGENTS.md 和 .agents/skills/stepharbor/SKILL.md，并遵循同一工程原则。
从框架源码目录查询相关能力索引、签名与测试。
业务能力、验证和临时代码退役由所属工程维护。
未经授权不得修改上游或泄露私有业务代码。
```

上述路径以业务仓库根目录为基准。从父工作区启动 AI 时明确两个仓库路径并加载各自规范；子模块或 Monorepo 按实际路径导航，不假定任意子目录 AGENTS 会自动加载。

优先采用代理原生 Skill 安装机制。例如 Codex 可将固定版本的完整 `.agents/skills/stepharbor` 目录复制到业务工程的 `.agents/skills/` 下（仅在目标不存在时执行）。安装副本不是新的规范源，框架升级时显式同步，并保留对应源码 checkout 供能力和接口查询。不要覆盖团队配置，也不必为了开发 Skill 启动运行时服务。

在框架根目录发现能力：

```sh
python3 scripts/plugin_catalog.py --find '批处理 缓存'
```

仅使用 API 的代理读取同一框架 ref。Skill 是决策约束，不保证 AI 行为；编译、测试及 CI 负责确定性验证。

## 3. 联合开发与贡献

需要修改框架时使用团队 Fork 和功能分支。业务逻辑留在业务工程，通用机制优先扩展现有框架契约。同步迁移实际调用和示例，按风险决定是否 Review。能力索引和退役记录由能力所有者维护，根据规模和真实需要建设，不强制每个工程复制完整目录。

在工作区父目录运行：

```sh
(cd stepharbor && go test ./...)
(cd business && go test ./...)
```

提交前执行实际 gofmt。并发、持久化、恢复等受影响时补充专项测试；MCP 等嵌套模块单独验证。Go Workspace 不会自动运行所有子模块的测试。

两个仓库分别提交和创建 PR，记录业务验证使用的准确框架提交。向上游贡献通用能力时使用脱敏最小复现及通用回归测试，不公开私有业务代码、数据或凭证。依赖变更必须联合验证后再合并。

## 4. CI 与可重复发布

团队各自配置 CI 和必要分支检查。源码联合开发时，CI 应检出相同的可信框架提交至约定的相邻目录并使用同一 Workspace，或显式使用本地 replace。仅记录本地路径不足以保证可重复构建。

如部署环境明确提供相邻框架目录，可在 business/ 内执行 `go mod edit -replace=github.com/liangyt123/stepharbor=../stepharbor`，再用 `GOWORK=off go test ./...` 验证脱离 Workspace 的构建。此方式仍依赖固定源码，不能验证远程依赖解析。普通远程依赖应固定包含标准模块路径且经过验证的发布版本或提交、移除本地 replace，并用 GOWORK=off 验证正式依赖。

不要提交个人机器绝对路径，不静默修改已有工作区。除非团队明确采用可移植布局，否则 go.work 保持本地。分支保护只约束可确定验证的规则，不要求每次开发都进行 AI Review。公共检查有真实跨工程复用需求时再提取。

以上是现有能力支持的源码接入实践，不引入新的安装器、发布服务或跨仓库编排引擎。
