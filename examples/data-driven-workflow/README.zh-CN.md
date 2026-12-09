# 数据驱动工作流服务

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-data-driven-workflow.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example data-driven-workflow`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。

这是一个最小独立应用：应用注册可信 Go 能力处理器，工作流定义只保存为 JSON 数据，并引用已经注册的能力名称和版本。运行时仍然使用 StepHarbor 原有的持久化 DAG，不会再引入一套调度器。

## 启动应用

在仓库根目录执行（Go 1.25+；SQLite 需要 CGO 和 C 编译器）：

```sh
export STEPHARBOR_TOKEN="$(openssl rand -hex 32)"
go run ./examples/data-driven-workflow
```

服务监听 `127.0.0.1:8787`。可用 `WORKFLOW_APP_DIR` 修改 SQLite 数据目录。Token 必须保密，并在 MCP Bridge 进程中使用同一个值。

## 连接 MCP Bridge

在另一个终端中设置相同的 `STEPHARBOR_TOKEN`：

```sh
cd plugins/mcp
STEPHARBOR_URL=http://127.0.0.1:8787 go run .
```

默认使用 stdio 传输。MCP 定义存储默认位于
`<用户配置目录>/stepharbor/workflows`，可通过
`STEPHARBOR_WORKFLOW_DIR` 指定。若进程没有系统用户配置目录，会回退到
`<临时目录>/stepharbor/workflows`；生产环境如需跨进程保留定义，应显式指定目录。

## 定义并提交工作流

先用 `list_workflows` 发现 `workflow-runtime`，再调用
`describe_workflow`。输入 Schema 的
`x-step-harbor-capabilities` 扩展会列出应用注册的能力名称、版本和输入 Schema。

通过 `save_workflow_definition` 保存以下定义：

```json
{
  "id": "addition",
  "version": "1",
  "description": "三节点依赖链累加",
  "nodes": [
    {"id":"seed","capability":"math.add","capability_version":"1","input":{"value":2}},
    {"id":"middle","capability":"math.add","capability_version":"1","input":{"value":3},"depends_on":["seed"]},
    {"id":"final","capability":"math.add","capability_version":"1","input":{"value":5},"depends_on":["middle"]}
  ]
}
```

随后依次调用：

1. `compile_workflow_definition`：检查定义结构并预览 DAG，不提交任务。
2. `validate_workflow_definition`：通过应用服务校验每个能力调用。
3. `submit_workflow_definition`：再次校验并使用调用方指定的稳定 `run_id` 提交 DAG。
4. 使用 `get_status`、`get_partial_result` 和 `get_result` 查看执行状态和结果。

最终节点输出 `{"value":10}`。定义版本不可覆盖，修改时使用新版本；新执行使用新 run ID。提交响应不明确时，应使用原 run ID 对账，不要直接生成新 ID。

## 架构边界

- `plugins/workflow` 负责定义校验、能力注册快照和 DAG 编译。
- `plugins/mcp` 负责定义版本存储，以及 save/list/get/compile/validate/submit 工具。
- 应用服务负责最终能力校验、DAG 准入、持久化执行和结果读取。
- 定义存储属于 MCP Bridge 进程；DAG 检查点属于应用存储，需要分别备份。
- 只有应用显式注册的 Go 处理器可以执行。定义不能加载包、调用任意函数或执行模型生成的源码。
- DAG 按至少一次语义执行；能力处理器中的外部副作用必须具备幂等和持久化对账机制。
- 能力版本由应用维护。处理器行为改变时应升级版本并重启应用。
- 当前版本只支持按拓扑顺序声明的依赖图，不支持条件表达式或任意动态代码。

示例使用本地 SQLite、合成算术能力和仅监听 loopback 的操作服务，不是多租户公网 API。
