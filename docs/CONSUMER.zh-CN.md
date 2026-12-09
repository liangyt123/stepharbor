# 独立业务工程接入指南

[English](CONSUMER.md) · [应用 API](APPLICATION.zh-CN.md) · [扩展开发](EXTENSIONS.zh-CN.md)

StepHarbor 是 Go 库，不要求启动独立框架服务，也不是新的 Workspace 管理器或代码生成器。业务团队独立负责仓库、领域模型、数据、部署和 CI。

## 1. 从空工程安装并运行

安装 Go 1.25+；本 SQLite 示例需要 C 编译器（Debian/Ubuntu 可执行 sudo apt-get install build-essential）。选择包含配置插件及消费方示例、已经验收的实际版本或提交。以下为 Bash 命令，先替换 REVISION 占位符，不要将浮动分支作为发布依赖。

```sh
mkdir business
cd business
export GOWORK=off
go mod init example.com/business
MODULE=github.com/liangyt123/stepharbor
REVISION='<reviewed-version-or-commit>'
go get "$MODULE@$REVISION"
framework=$(go list -m -f '{{.Dir}}' "$MODULE")
cp "$framework/testdata/downstream/main.go" .
cp "$framework/testdata/downstream/main_test.go" .
cp "$framework/testdata/downstream/config.yaml" .
go mod tidy
go test -mod=readonly ./...
APP_CONFIG=config.yaml APP_WORKERS=3 go run -mod=readonly .
go list -m "$MODULE"
```

预期输出 Result: 42。测试提交持久任务，重新打开同一数据库并读取原结果。新的业务执行使用新的 APP_JOB_ID；重复逻辑 ID 不会自动重跑。示例是消费方 CI 使用的普通 Go 代码，不引用 internal 包。提交 go.mod 和 go.sum，不提交 app.db 或密钥。

### 无数据库、无 C 编译器的快速接入

首次验证不需要持久化时，在空 Go Module 中使用固定版本的内存消费方示例：

```sh
export GOWORK=off CGO_ENABLED=0
go mod init example.com/business
MODULE=github.com/liangyt123/stepharbor
REVISION='<reviewed-version-or-commit>'
go get "$MODULE@$REVISION"
framework=$(go list -m -f '{{.Dir}}' "$MODULE")
cp "$framework/testdata/downstream-memory/main.go" .
go mod tidy
go run -mod=readonly .
```

预期依次输出 Result: 42 和 Result: 44。内存状态在应用关闭或进程重启后丢失。
该示例已纳入消费方 CI；业务开发仅修改类型化业务函数及其测试，不另建调度器，
也无需读取 Worker 内部实现。需要持久化时改用 SQLite 或其他存储示例。

### 下载预编译 CLI

正式验收版本发布后，在 [GitHub Releases](https://github.com/liangyt123/stepharbor/releases)
下载对应系统及架构的压缩包和 SHA256SUMS。发布前仍可采用下方固定版本的
go install 方式。发布流水线在六种原生平台启用 CGO=0 构建并测试：

| 系统 | 下载文件 |
| --- | --- |
| Linux / WSL x86-64 | stepharbor-linux-amd64.tar.gz |
| Linux / WSL ARM64 | stepharbor-linux-arm64.tar.gz |
| Windows x86-64 | stepharbor-windows-amd64.zip |
| Windows ARM64 | stepharbor-windows-arm64.zip |
| macOS Intel | stepharbor-darwin-amd64.tar.gz |
| macOS Apple Silicon | stepharbor-darwin-arm64.tar.gz |

解压前核对压缩包完整 SHA256 与清单中对应文件的值。Linux 可运行
`sha256sum <压缩包>`，macOS 使用 `shasum -a 256 <压缩包>`，
PowerShell 使用 `Get-FileHash <压缩包> -Algorithm SHA256`。
解压后将程序放入用户有权限且已加入 PATH 的目录，保留 LICENSE，执行
`stepharbor version` 与 `stepharbor env check --profile cli`。
基础命令无需 Go、Python 或 C 编译器；业务 Go 编译与审计仍需要其实际工具链和后端依赖。
预编译 CLI 不包含 SQLite 演示服务，不自动安装系统软件或替换二进制；macOS 产物并非公证安装包。
请通过可信渠道核对发布来源，SHA256 本身不是签名。

维护者：仅 main 历史中准确提交的 CI 和 Self-CI 成功，且六平台原生测试和构建
均通过后，稳定 v0.x.y 或 v1.x.y 标签才能生成 Draft Release。
正式发布前审阅产物、测试结果及发布说明；PR 仅生成构建产物，不创建 Release。
本 PR 不会自动创建标签或公开发布。

### 开发 CLI

选择包含这些命令的已验收版本，安装不依赖 CGO 的 CLI：

```sh
CGO_ENABLED=0 go install github.com/liangyt123/stepharbor/cmd/stepharbor@$REVISION
go mod download github.com/liangyt123/stepharbor
stepharbor version
stepharbor init
stepharbor doctor
stepharbor audit
```

将 Go 二进制目录加入 PATH。init 使用当前固定依赖的模块源码，AGENTS.md 不存在时创建；已有文件缺少 StepHarbor Skill 导航时仅在末尾追加独立说明，保留原规则与自定义导航；重复执行不会重复追加。拒绝覆盖不同的 Skill。audit 调用依赖版本对应的现有架构审计工具，仍需要 Go 和目标工程的编译环境。这些开发命令禁用 GOWORK 并拒绝本地 replace；源码联合开发遵循多仓库指南。纯 Go CLI 不提供 SQLite serve 命令；需要演示服务时使用启用 CGO 的构建。当前不会自动更新、安装 CI 或提交贡献；下文说明显式审阅后提交 Issue 的方式。

### 更新提醒与升级预览

稳定版 CLI 在交互式执行 init、version、help、audit 或 check 时检查官方 GitHub
最新 Release。请求超时 2 秒，不发送业务工程标识、凭证或源码。元数据缓存在系统
用户缓存目录，成功检查后 24 小时刷新，失败后间隔 1 小时重试。离线诊断、JSON 命令、
暂存区 Hook、CI 及重定向标准流时不自动联网。设置 STEPHARBOR_NO_UPDATE=1
可禁用版本检查联网。提醒写入 stderr，不修改业务文件或自动安装。

```sh
stepharbor outdated
stepharbor outdated --offline
stepharbor update --check
stepharbor update --preview --to v0.1.0
```

将示例 v0.1.0 替换为实际审阅版本。显式检查默认刷新 Release，离线时只读缓存。
JSON 分别报告 CLI 版本、业务工程选定的框架版本、稳定 Release 及检查状态。
源码开发构建和 Go 伪版本不直接与稳定标签比较。没有 Release、网络失败或未知状态
均不代表已经是最新版；缓存结果可能过期。preview 支持明确的稳定版本或 Go 伪版本，使用临时模块文件实际求解并验证目标，
报告依赖变更与可用的 Skill 差异。可能下载到 Go 缓存，不修改业务模块文件、Skill 或 CLI。
API 与持久化兼容性仍需单独验证。先审阅目标与校验值。CLI 自身可独立升级，业务依赖继续使用
下方经审阅的 Go Module 升级和 Git 回滚流程；Skill 可单独同步，Workflow 仍需手动审阅修改。
不要覆盖业务团队规则，也不要隐式回滚持久数据。

### 初始化错误与恢复

执行 `stepharbor init --json`，成功时 stdout 输出 JSON，失败时 stderr 输出结构化错误且退出码为 1。其他命令可使用全局前缀 `stepharbor --json-errors COMMAND` 统一输出返回错误；不会改变子进程输出或各命令自身成功输出。错误包含 schema、status（failed 或 partial）、code、phase、file、message、action、retryable、completed 和 pending 等适用字段。尚未分类的错误使用 COMMAND_FAILED；JSON 不输出原始系统错误或私有路径，人类模式可查看本地详情。

初始化先预检已有导航、需要时的追加权限、Skill 目标与模块规范，再安装完整暂存的 Skill。已有导航的只读 AGENTS.md 不需要写入权限。常见错误码包括 AGENTS_INVALID_FILE、AGENTS_READ_FAILED、AGENTS_WRITE_DENIED、AGENTS_CONCURRENT_CHANGE 和 SKILL_CONFLICT。修复相应问题后再重试，不覆盖业务规则。Skill 已就绪但导航失败时 status 为 partial，completed 包含 skill，pending 包含 agents_navigation。AGENTS_WRITE_FAILED 可能意味着部分追加或新文件未完整写入；先检查 Git diff，仅修复缺失导航，再重试。retryable 是恢复建议，不代表可以盲目重试。应用阶段失败可能保留新建的父目录；整个初始化并非原子事务，须确保工程未被同时编辑。不自动截断或删除 AGENTS.md。

### 实际升级与回滚业务依赖

先审阅目标 Release。在独立 Git 工程提交 go.mod 和 go.sum，确保操作期间没有其他编辑。

```sh
stepharbor update --preview --to v0.2.0
stepharbor update --apply --to v0.2.0
git diff -- go.mod go.sum
stepharbor check
# 审阅并提交模块文件，再单独同步 Skill。
# 从已审阅的旧本地提交准确恢复两个模块文件：
stepharbor update --rollback --ref FULL_COMMIT_SHA
```

示例版本不代表已经正式发布。apply 使用 Go 原生依赖求解器和临时 modfile，验证选中的框架版本（无框架 replace），执行 go mod verify，并在原始提交字节仍一致时才替换 go.mod 和 go.sum。rollback 从指定提交读取准确的两个文件，拒绝会改变历史文件内容的验证结果。两种操作都拒绝模块文件存在未提交或已暂存修改。可能下载模块依赖并建立临时恢复目录。双文件替换不是原子事务；若恢复失败，保留报告的备份目录并审查 Git 差异。这不等于应用兼容性测试，仍须执行实际业务测试及审查传递依赖变更。未提交的升级应自行查看 diff 后使用原生 Git restore 恢复两个文件。CLI、CI、Skill 和持久数据独立管理，不自动回滚二进制或数据。


preview 和 apply 都接受 Go 选定的准确伪版本，例如
`v0.0.0-20261208151628-c6ceb0260304`（仅示例，不代表推荐升级）。
preview 也接受 main 或 latest，通过 Go 配置的代理/网络策略解析一次，并输出
requested_target、准确 target 和 apply_command。审阅后执行报告中的固定升级命令；
apply 不接受浮动引用。Go 的 latest 优先稳定版本，无发布时可能返回伪版本。
代理元数据可能滞后，不保证是查询瞬间 GitHub 上的最新提交。
不支持的解析版本（如普通预发布标签）和检查时间戳仍拒绝。
默认 update --check 仍只检查稳定 Release。

```sh
stepharbor update --preview --to main
stepharbor update --preview --to latest
# 审阅其中一份报告后，执行报告中的固定 apply_command。
```
preview 与 apply 一样要求已提交的模块文件，使用 Go 的网络和缓存配置。
预览 stdout 输出 schema 2 JSON，求解诊断写入 stderr。报告实际选中的模块依赖变更、
变化的模块文件名、已缓存的 Skill 文件差异及本地 Skill 状态；缓存源码缺失则为 unknown。
API 与持久化兼容性明确为 not_checked，需检查发布兼容报告并执行实际业务测试。
apply 会重新求解，不自动安装 CLI 或同步 Skill。--offline 仅适用于 Release 元数据检查。
报告可能含业务依赖名称及本地 replace 路径，仅在审阅后分享。

### 校验固定版本 Skill

初始化、升级依赖或修改指导文件后执行 `stepharbor check --skill`。
离线解析独立工程固定依赖（拒绝 replace），逐个比较已安装 Skill 与缓存模块
中的相对文件名及普通文件字节。缺失、多余、修改及符号链接均失败，不覆盖文件。
不同版本若指导文件完全相同则通过；该校验不是对已被污染的本地缓存的身份认证，
模块可信性与校验和仍需独立验证。已安装 Skill 或 AGENTS.md 含导航时，
普通 `stepharbor check` 也执行此检查。未安装指导的纯 Go 库用户不受影响；
团队若强制要求 Skill，即使目录和导航均被删除也要失败，应在 CI 显式执行
`check --skill`。暂存区格式 Hook 不变。失败时通过 init 或经审阅的 sync 解决。

### 同步已安装的 Skill

完成经过审阅的 Go Module 升级后，明确指定实际安装过的旧模块版本。新旧两个版本
都必须在本地模块缓存中；如缺失，先显式下载。以下 v0.1.0 应替换为真实旧版本：

```sh
go mod download github.com/liangyt123/stepharbor@v0.1.0
stepharbor env setup
stepharbor sync --from v0.1.0
stepharbor sync --from v0.1.0 --apply
```

默认仅预览。只有本地 StepHarbor Skill 完整内容与指定旧版本完全一致时，apply 才会
替换为当前依赖版本。拒绝覆盖本地修改、多余或缺失文件及符号链接目录；已匹配当前
版本时不重复修改。新目录先在同级暂存，替换失败时恢复旧目录；若恢复失败则报告备份
位置。操作时确保工程未被同时编辑，并使用 Git 保存变更。反向同步时先恢复经过审阅的
旧 Go 依赖，再从已经安装的新 Skill 版本同步。此操作不是自动依赖、二进制、CI 或持久化
数据回滚。sync 不修改 AGENTS.md 或其他业务规则；缺少导航时执行 init 追加，审查 Git 差异。

### 环境管理

基础二进制不强制依赖 Python、Docker、数据库或 C 编译器；Go、Git 仅在相应流程中需要。在业务工程执行：

```sh
stepharbor env
stepharbor doctor
stepharbor env check --profile build
stepharbor env check --profile contribute
stepharbor env check --profile development --require python3 --require docker
stepharbor env export --profile build > environment.json
stepharbor env setup
```

env 展示 CLI 宿主环境及可选工具是否存在，可在模块外使用。doctor 和 env check 默认使用 development。支持 cli、development、build、contribute、serve 五种检查场景。只有 build 场景加载当前构建的 Go 包依赖图，检测实际选中的 CGO 源文件及配置的 C 编译器。CGO 禁用时发现 SQLite 驱动引用仅产生警告，不代表业务实际使用 SQLite；仍须进行真实编译及后端测试。serve 只检查 CLI 是否启用 CGO 构建，不代表数据库健康。

可重复使用 --require TOOL 显式选择业务所需工具，只检测 PATH 中是否存在，不代表版本兼容或服务可用。检查使用本地 Go 工具链和模块缓存，关闭 Workspace 及远程模块查询，超时为 15 秒。必需项失败或无法确认时，doctor 和 env check 返回非零退出码。env export 输出版本化 JSON 到 stdout，不包含原始路径和子进程错误，分享前仍应审阅。env setup 显式使用 Go 的正常代理和校验配置下载已固定的框架模块，可能更新缓存和 go.sum；不升级依赖、不安装系统软件。其他环境由 Go、系统包管理器、独立虚拟环境或固定版本的容器镜像管理。

## 2. 选择业务入口

| 需求 | 推荐 API |
| --- | --- |
| 单个类型化函数 | RunTask（单次）/ BindTask（服务） |
| 顺序流程 | workflow.Flow(recordcodec.RecordOptions{}, ...) + Bind / RunFlow |
| 多父依赖图 | BindDAG |
| 有界候选与多轮决策 | BindSearch / RunSearch |
| 递归派生汇聚 | BindTree / RunTree |
| 无状态精排和相似度 | plugins/matching、src/rank、src/similarity |

临时状态使用 preset.Memory()，本地持久文件使用 preset.SQLite(path)，外部存储使用 preset.SQL 或 preset.Redis 并由调用方管理连接。preset 导入路径为 github.com/liangyt123/stepharbor/plugins/storage/preset。常驻服务仅 Open 一次，Start 前绑定全部计划，请求复用 Handle，退出时按期限 Shutdown/Close。业务不再实现第二套调度器。详见[应用指南](APPLICATION.zh-CN.md)。

仅使用 Memory 时，不要导入综合 preset 包，直接选择原生存储工厂和已有记录编解码器：

```go
import (
    "github.com/liangyt123/stepharbor"
    "github.com/liangyt123/stepharbor/plugins/codec/record"
    "github.com/liangyt123/stepharbor/plugins/storage/memory"
)

func memoryConfig() stepharbor.Config {
    return stepharbor.Config{
        Storage: memory.Storage(),
        RecordCodec: record.RecordOptions{},
    }
}
```

该配置可用于 Open、RunTask 或 RunFlow。Memory 后端不需要外部数据库和 C 编译器。[独立消费方示例](../testdata/downstream-memory/main.go) 在 CI 中检查 CGO=0 构建、实际包依赖闭包及运行结果。Go Module 下载依赖与实际编译依赖不同。关闭应用或退出进程后 Memory 状态丢失。

需要隔离依赖时直接使用 stepharbor.Config，从下表选择唯一的 Storage 工厂（路径相对于 plugins/storage），不要导入综合 application 或 preset（包括 preset.New）。

| 后端 | Storage 工厂 | 构建及运行要求 |
| --- | --- | --- |
| Memory | memory.Storage() | 进程内，无外部数据库 |
| SQLite | sqlite.Storage(path) | CGO 和 C 编译器；应用拥有文件连接 |
| SQL（PostgreSQL/MySQL） | sqljoin.Storage(gormqueue.Store{DB: db}, prefix) | 仅导入所选 GORM 方言；调用方管理连接 |
| Redis | redisqueue.Storage(redisqueue.Store{Client: client, Prefix: prefix}) | 单实例 Redis；调用方管理客户端 |

sqljoin 对应 plugins/storage/orchestration，redisqueue 对应 plugins/storage/redis。SQL 工厂不绑定具体方言。使用稳定、独立前缀，借入连接在应用 Close 前保持可用；Redis 配置持久化与 noeviction。独立 Redis、PostgreSQL 示例分别位于 testdata/downstream-redis、testdata/downstream-sql，SQLite 示例位于 testdata/downstream。CI 检查实际编译依赖闭包并在对应独立测试后端运行任务。

## 3. 配置与资源

可选[配置插件](../plugins/config/README.zh-CN.md)依次加载默认值、一个 JSON/YAML 文件、env 标签覆盖，并执行领域校验。示例通过 APP_CONFIG 选择配置文件，APP_DATABASE 和 APP_WORKERS 覆盖对应值。空路径明确表示不加载文件。资源打开前必须校验成功，不打印密钥。团队自己维护部署凭证和业务约束。

将校验后的值映射到现有 preset 或 stepharbor.Config。Workers 是每计划并发，不是全局上限；共享 CPU、数据库、网络等许可使用 Resources。不要反序列化运行时对象和回调，也不要在运行中随意修改持久化策略。

## 4. 测试与 CI

领域函数使用普通单测。持久化集成测试使用 t.TempDir 内独立 SQLite 文件，覆盖失败、重复身份、取消、重启、外部副作用幂等。生产使用 SQL/Redis 时，以专用测试实例验证实际后端。Memory 不具备跨进程恢复能力。

框架 consumer job 在 GOWORK=off 下创建全新 Go Module。PR 使用明确的临时 replace 验证候选源码；main 使用准确提交的远程依赖且无 replace，只有后者验证远程分发。业务 CI 固定 Go 版本并提供必要编译器和服务：

```sh
export GOWORK=off
test -z "$(go list -m -f '{{if .Replace}}{{.Replace.Path}}{{end}}' github.com/liangyt123/stepharbor)"
go mod verify
go test -mod=readonly -count=1 ./...
go test -mod=readonly -race ./...
go build -mod=readonly ./...
```

审查 go.mod 中其他本地替换，记录实际依赖版本。源码集成通过不等同于发布验收通过。

### 公共工程质量检查

本地、Git Hook 和公共 CI 共用 CLI 的检查实现。在 Go Module 根目录运行，嵌套模块分别检查：

```sh
stepharbor check
stepharbor ci run
stepharbor check --race
stepharbor hooks install
stepharbor hooks status
stepharbor hooks uninstall
```

完整检查包含 Module 内 Go 格式（跳过隐藏、下划线、vendor 和嵌套模块目录）、模块缓存完整性、go vet、go test；关闭 GOWORK，vet/test 使用 readonly 模块模式。不会自动格式化或暂存文件，保留当前构建环境。Go 可能下载依赖并运行项目测试。Race 需要相应 CGO 工具链。Hook 只检查准确暂存区 Go 字节，不测试未暂存代码，不替代框架内部 Hook。Git 运行时需要 CLI 和 Go 在 PATH 中。已有自定义 hooksPath 或 pre-commit 不覆盖，请手工接入命令。卸载只删除内容一致的受管 Hook，Git Worktree 可能共享 Hook。

选择包含 consumer-ci.yml 的已审阅上游完整提交 SHA，并确保业务固定的框架依赖包含 CLI check 命令。Workflow 引用与 Go 依赖分别固定，公共 CI 安装业务选择的框架版本对应 CLI，不使用 latest。

```sh
stepharbor ci init --ref FULL_COMMIT_SHA
# SQLite 或 Race 测试显式启用 CGO：
stepharbor ci init --ref FULL_COMMIT_SHA --cgo --race
```

任选一种初始化方式，生成 .github/workflows/stepharbor-consumer.yml，不覆盖已有文件，审阅后提交。已生成时手工更新审阅过的 SHA 与配置。公共 Workflow 当前支持 Linux 下根 Go Module，默认关闭 CGO，使用只读 contents 权限，拒绝框架 replace，并执行同一 check 命令。不自动配置业务服务容器、不替代团队自己的 CI，额外任务由业务仓库维护。框架独立消费方 fixture 在 CI 运行候选 CLI；发布后仍需验收真实跨仓库 Workflow 调用。


## 5. 部署

上述 SQLite 消费方的 Linux 容器构建示意（不是已经验证的镜像）：

```dockerfile
FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 go build -mod=readonly -o /out/business .

FROM debian:bookworm-slim
RUN mkdir /data && chown 10001:10001 /data
COPY --from=build /out/business /usr/local/bin/business
USER 10001:10001
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/business"]
```

```sh
docker build -t business:dev .
docker run --rm -v business-data:/data \
  -e APP_DATABASE=/data/app.db -e APP_WORKERS=4 \
  -e APP_JOB_ID=container-first business:dev
```

SQLite 使用可写持久卷而不是容器层。生产固定镜像 digest，补齐业务依赖的运行库和证书。常驻服务响应 SIGTERM，先停止入口，Drain 期间保留必要依赖，在期限内调用 App.Shutdown。凭证不写入镜像。外部副作用使用稳定幂等键和对账；租约 Fence 不提供外部 exactly-once 保证。

## 6. AI 辅助与跨团队开发

日常业务开发使用已安装 Skill 的下游快速路径：一次解析固定版本，按需阅读对应公开指南和示例，缺少签名时使用 `go doc`，通过编译和业务测试验证。仅在真实能力缺口或重要风险出现时检查框架实现、完整索引与维护规则。旧版自动生成的 AGENTS.md 导航按任务范围理解。同步 Skill 后检查旧生成语句 `Read its AGENTS.md, Skill, capability indexes and relevant source/tests before editing.`；若存在，仅将这句旧导航改为“日常应用开发遵循已安装 StepHarbor Skill 的下游快速路径，仅在任务范围或实际风险需要时检查框架内部实现”。保留团队自有规则；init 和 sync 不自动覆盖现有导航。授权升级依赖后显式同步 Skill。

业务 AGENTS.md 记录自身领域约束，并导航至固定框架版本的[Skill](../.agents/skills/stepharbor/SKILL.md)。使用版本匹配的源码 checkout 查询能力，通过代理支持的原生方式加载 Skill。仅使用开发指导无需启动 MCP。需要同时修改框架与业务时参考[多仓库实践](DEVELOPMENT-WORKSPACE.zh-CN.md)，不要把联合 Workspace 作为普通接入的必经步骤。能力索引用于发现，不能替代实际签名和测试。

## 7. 升级与排障

先审阅目标版本及 API/语义变更，再执行 GOWORK=off go get github.com/liangyt123/stepharbor@实际验收版本，go mod tidy 和业务集成/Race 测试。审查并固定 go.mod/go.sum。备份持久数据；修改计划版本和存储结构前验证恢复与兼容性。没有明确恢复方案时，不要用旧二进制直接访问不兼容的新数据。

| 问题 | 核查 |
| --- | --- |
| 依赖下载失败 | 实际版本或提交、标准模块路径、代理和网络、Go 版本 |
| API 不存在 | 使用固定版本的 go doc 和指南，而非浮动 main |
| SQLite 编译失败 | CGO_ENABLED=1 与 C 编译工具链 |
| 配置错误 | 文件后缀/大小、未知字段、环境变量类型、校验阶段；不输出密钥 |
| 任务 ID 重复 | 查询原身份；新业务使用新 ID |
| 任务不完成 | Start 前绑定、上下文期限、存储和 Worker 错误、共享许可、任务状态 |
| 重启丢失状态 | 持久后端、稳定计划版本、前缀与任务身份 |

## 8. 外部验收与反馈

远程依赖解析、独立消费方示例、恢复测试、框架 CI 和准确版本审查都通过后才验收消费方发布。真实下游业务工程是独立里程碑。记录首次接入成本与业务代码量，用脱敏最小复现反馈通用能力缺口，分别向上游贡献 PR。不要复制框架内部实现，也不要泄露业务私有数据。

### AI 驱动下游能力沉淀

下游由正在开发工程的 Coding Agent 调用同一套 CLI；StepHarbor 不安装模型、
后台 Agent 或新的执行引擎。首次接入时执行 `stepharbor init`、
`stepharbor doctor`、`stepharbor hooks install`；使用 GitHub Actions 的团队
再执行 `stepharbor ci init --ref FULL_COMMIT_SHA`，其中 SHA 为已审阅的上游提交。
审阅并提交生成的指导与 CI 文件。Hook 仍是显式本地安装，不覆盖自定义 Hook。

每次完成有意义的业务实现后，Agent 主动检查改动，核对固定依赖版本和已审阅的
上游版本。先用 `stepharbor search "docker executor"` 查找契约，必要时执行
audit 与 harvest scan。静态候选只是提示；即使不存在重复函数体，单个通用适配器
也可能值得贡献。

例如旧版框架不支持 Windows Docker npipe，下游已经实现本地执行器。AI 应先
核对上游 executor 是否已经支持；若已支持则验证并迁移，不重复提 Issue。
若确实缺失，则在独立框架工作区实现最小通用补丁和合成回归测试，保留本地
传输限制、隔离和清理机制；真实 Windows Docker Desktop 验收未执行时不能声称
运行支持已验证。

提案 JSON 由 AI 生成，不要求用户填表。它是本地草稿，不代表已验证缺陷或公开授权：

```sh
stepharbor help contribute
stepharbor contribute prepare < /path/to/agent-proposal.json
stepharbor contribute list
stepharbor contribute preview PROPOSAL_PATH
```

输入仍使用现有 proposal 字段（kind、title、closest_contract、gap、reuse_case、
ownership、disposition、reproduction、acceptance）；schema 与 framework_version
可省略。CLI 自动解析固定模块版本、拒绝冲突版本、校验并独占写入当前 worktree
的 Git 元数据目录 `stepharbor/contributions/proposal-ID.json`；ID 根据规范化提案内容自动生成，重复内容复用已有草稿，返回包含绝对路径
及框架版本的 JSON。后续 check、preview、issue、pr-preview、pr 使用该路径。
`contribute list` 返回本地路径 JSON，不查询远端状态。文件不进入业务 Git
提交，不自动上传。PowerShell 下可使用 Agent 写好的 UTF-8 文件，将内容通过
管道传入标准输入（必要时配置原生命令 UTF-8 编码）。
不要在提案中保存凭证；私有报告和证据应单独保管。prepare 不覆盖已有草稿，
修改草稿后重新预览并获取校验值，或者重新 prepare 修订内容自动生成新 ID。

已安装的 pre-commit 仍执行 `check --staged`；格式检查通过且存在本地草稿时，
仅向 stderr 输出通用提醒。不调用模型、不执行审计、不联网、不上传。
自定义 Hook 仍可直接调用同一命令。下游 CI 继续执行确定性构建和测试，语义
发现由外部 Agent 在开发阶段完成，而非每次提交强制运行。

公开贡献默认禁止。下游仓库所有者必须明确允许提案类型，例如仅允许框架 Bug：

```sh
git config --local --add stepharbor.contributionAllow bug
git config --local --add stepharbor.contributionDeny private.example.test
```

其他允许类型为 capability、rule、documentation。配置由团队所有者控制，
Agent 不得自行授予权限或修改拒绝标识。可通过
`git config --local --unset-all stepharbor.contributionAllow` 撤销全部授权。
Issue / Draft PR 提交前检查类型权限、常见凭证与团队配置的私有字符串；
仍需明确授权准确的已审阅内容，不输出匹配到的敏感值。

在任何公开代码推送之前，从下游工作区执行：

```sh
stepharbor contribute patch-check /path/to/separate/stepharbor REVIEWED_BASE_SHA
```

命令检查干净、独立框架工作区的有界线性提交历史，包括中间补丁、提交消息与
作者身份，检测常见凭证与团队指定私有字符串；拒绝二进制、符号链接、子模块和
合并提交等不支持的变更。所有者须验证 base 为可信公开上游提交，审阅完整历史、
代码来源、许可证、私有标识、业务逻辑及合成测试，再授权推送准确的 head。
公开 push 本身就会披露代码，不能等创建 PR 后才检查。
此本地检查不是语义隐私证明，不约束其他 Git/gh 客户端，不隔离 Agent 的系统权限，
也不自动验证远端补丁历史。企业强制隔离仍需单独控制凭证、网络出口和写权限。
禁止复制私有源代码、内部报告、客户数据和保密算法到公开贡献。

得到明确公开授权后，AI 使用下文现有 Issue / Draft PR 命令提交经审阅的内容。
将上游引用和绕过实现的退出条件记录到团队现有维护记录或 retirement ledger，
不强制增加第二套台账。后续通过 `contribute status issue NUMBER` 或
`contribute status pr NUMBER` 跟踪；确认实际修复版本、升级依赖、同步 Skill、
替换本地绕过代码，并运行真实业务场景和 `stepharbor check`。记录结果并验收
迁移后再归档或删除本地草稿。上游 PR 合并不等于下游迁移完成。
不自动 Fork、推送、公开提交、合并或升级版本。

### 跨工程能力与规则贡献

业务流程可运行后，在本地执行已有架构审计，查看固定版本的 Core 和 Plugin 能力索引，按 Skill 的沉淀原则优先复用已有能力、保留领域专属逻辑。发现真实通用缺口时，每项能力或规则建立独立提案：

```sh
stepharbor search "batch scheduling"
stepharbor audit -output architecture-report
stepharbor harvest scan architecture-report.json > harvest-local.json
stepharbor harvest proposal.json
# 手工或使用编码 Agent 填写 JSON，使用合成数据和最小复现。
stepharbor contribute check proposal.json
stepharbor contribute preview proposal.json
# 获得授权并审阅完整公开标题、正文后，再执行：
stepharbor contribute issue proposal.json --reviewed REVIEW_DIGEST
```

search 和 harvest scan 离线读取业务工程已下载的固定版本能力索引。search 输出排序后的关键词匹配、包名以及可用的 API、源码和文档导航（JSON）。scan 复用已有架构审计的六类静态证据：相同函数体、执行路径重叠与重复、组件重叠、转发链、共享机制；发现框架限定包名时附加对应索引导航。没有匹配不代表框架没有相关能力。报告记录目录版本、总数和省略数，最多输出 200 个候选，接受不超过 64 MiB 的审计 JSON。开发者需要核对审计和索引版本是否一致。**候选报告仅供本地审阅**，包含原始证据和可能的私有标识符、路径，不能直接公开；候选不等于重复机制、可抽取能力或实际运行行为的证明。审查真实源码、契约和测试后另行填写脱敏提案。

harvest FILE 是 contribute init 的别名，只生成空白结构化提案，不自动判断架构或导出源码。填写实际测试的框架版本（可参考 doctor）、已有最接近的契约、缺口、独立复用场景、归属边界、处理方式、脱敏最小复现及验收证据或待执行测试。支持 capability、rule、bug、documentation 四类提案，以及 extend、extract、fix 三种处理方式；直接复用或保留本地的决策留在业务工程。check 校验格式及必填字段，不保证证据真实或材料已脱敏。公开前逐项审阅，不包含私有仓库、凭证、客户数据和专有代码。

preview 输出公开目标仓库、标题、正文及审阅 SHA256。修改内容后必须重新预览审阅。issue 提交及下文显式 PR、状态命令通过已登录的 GitHub CLI（gh）联网，固定上游仓库为目标；issue，发送审阅过的标题和正文，不收集源码、审计报告、附件或工程配置。需要登录时由用户执行 gh auth login。代码贡献在 StepHarbor 独立 Fork/分支完成通用实现和测试，在 PR 中关联 Issue，经上游验收发布后迁移业务调用者。CLI 不自动复制代码、创建 Fork 或合并 PR。

### 提交并跟踪代码贡献

在独立公开 StepHarbor Fork（仓库名称为 stepharbor）或已授权的上游开发分支完成通用实现和测试，用户自行推送分支。使用已审阅提案和明确的远端分支：

```sh
stepharbor env check --profile contribute --require gh
stepharbor contribute pr-preview proposal.json YOUR_ACCOUNT:feat/generic
# 核对公开标题、正文、目标及实际远端代码差异。
stepharbor contribute pr proposal.json YOUR_ACCOUNT:feat/generic --reviewed REVIEW_DIGEST
stepharbor contribute status issue 123
stepharbor contribute status pr 124
```

PR 预览检查公开 Fork 归属（或上游仓库本身）、解析远端 head 提交号，并将其与准确 Draft PR 请求共同计算校验值。提交时再次检查，拒绝已变更的提案或 head。GitHub 按分支创建 PR，因此这不是服务端原子锁定：保持审阅过的分支不变并核对创建后的 PR head，不能用校验值代替代码审阅。CLI 只创建指向上游 main 的 Draft PR，不自动 clone、Fork、push、merge，也不读取业务工作区代码。status 对指定上游 Issue 或 PR 编号返回只读 JSON。继续在 GitHub 查看 CI、评审，待可信版本发布后再升级业务依赖。不会自动关联 Issue 或自动升级；可自行在提案中添加已审阅的 Issue 引用。
