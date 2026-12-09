# 外部执行与产物边界

[English](README.md)

Executor 提交、检查及请求取消服务定义的操作。HTTP 适配器调用 PUT /executions/{id}（JSON Spec）、GET /executions/{id}、DELETE /executions/{id}，返回 JSON Status。相同提交返回原执行，冲突 Spec 返回 409，未知 ID 返回 404。执行服务负责持久幂等、截止时间、鉴权、资源隔离与真实取消协议。提交前持久保存 ID、完整 Spec 与绝对截止时间；重试使用稳定 key。长任务使用持久回调或定时检查，不长期占用 Worker。

Artifact 引用含 SHA-256、长度与媒体类型。Filesystem.Put 流式写入有界临时文件，fsync 后原子链接摘要并 fsync 目录。Open 先校验尺寸与摘要，再返回 reader。目录须可信私有，默认本地文件不跨节点共享。无自动回收、云适配器、任意代码执行、GPU/Slurm 后端或外部取消保证。工作流提交失败前创建的文件可能成为孤儿，保留策略需考虑持久引用。若 Reader.Read 本身阻塞，context 无法强制中断。

科研示例使用实际 HTTP 客户端及 SQLite 执行账本，执行固定纯目标函数并保存内容寻址报告。仅为本地回环测试，无生产鉴权或沙箱；同步提交是测试简化，不代表长时执行服务。参见[科研示例](../../examples/scientific-discovery/README.zh-CN.md)与[测试编排](../../examples/automated-testing/README.zh-CN.md)。

## 状态核对原语

SubmitConfirmed、InspectConfirmed、CancelConfirmed 各执行一次明确的远程操作，校验请求身份与返回状态。不自动重试、轮询、结算预算、不信任回调提供的业务结果，也不将记录缺失自动转换成重新提交。回调、响应丢失或重启后可根据持久身份执行 InspectConfirmed；若业务明确选择重放提交，必须使用原始持久 Spec，并由远端保证幂等。非终态或缺失不代表完成或取消。截止时间、等待恢复、重试、产物验证和结算仍由业务编排决定。三个示例复用此原语，不引入独立编排引擎或后台核对循环。

## 实验性本地容器隔离

NewDocker 使用操作者配置的绝对 Docker CLI 路径、本地 daemon 端点、固定镜像 ID 和 Linux 容器入口。Unix 支持原有 `/var/run/docker.sock` 路径及 `unix:///var/run/docker.sock` URL；Windows 支持本地 `npipe:////./pipe/dockerDesktopLinuxEngine` 或 `npipe:////./pipe/docker_engine`。拒绝 TCP、SSH、远程命名管道与隐式 Docker context。入口须为 Linux 容器路径（如 `/bin/sh`），不是 Windows 宿主路径。Run 在创建容器前检查 daemon 是否可达及 Linux 隔离支持，仅传入有界 stdin。禁网、只读根目录、独立临时目录、非 root、去除 capabilities、no-new-privileges、seccomp、CPU/内存/PID 限额。拒绝镜像声明的卷，不挂载宿主目录、不自动拉取镜像、不降级。超时后独立请求删除容器，清理不确定时返回错误及容器名称；宿主崩溃仍需人工核对。只适合经过审核的短时可重复工具，不提供持久外部效果账本或任意代码安全保证。

通用容器隔离测试独立运行：`bash plugins/executor/run-sandbox-smoke.sh`。
Windows Docker Desktop 必须使用 Linux 容器模式；不支持 Windows 原生容器。真实 Windows 隔离验证请使用[英文指南中的 PowerShell 命令](README.md#bounded-local-container-execution-experimental)。
测试镜像位于 `testdata/Dockerfile`，不安装 Harness 或 DeepSeek 依赖。
DeepSeek 插件集成由其自身测试负责。

NewDockerWithLimits 支持操作员预先配置的有限资源额度（内存 64–16384 MiB、CPU 1–8、PID 16–512、tmpfs 1–256 MiB、单次超时大于零且不超过 5 分钟）。NewDocker 保留原有默认值。隔离策略不随额度变化；禁止 Agent 指定 Docker 参数。Lean 原生执行复用同一 Executor，每次候选及复查均在独立容器执行。DockerExitError 保存有界的 start/attach 诊断，退出码不单独证明容器或数学结果状态。
