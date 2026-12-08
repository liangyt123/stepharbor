# 插件

插件为可选静态 Go 包，复用 StepHarbor 核心执行机制；核心不得反向依赖插件。完整能力目录、子包、独立模块与文档入口见自动生成的 [catalog.json](catalog.json)。目录仅用于发现能力，不替代真实 API 和测试。

```sh
python3 scripts/plugin_catalog.py --find '证明'
```

每个顶层插件仅维护自己的 capability.json 和 README.md；复杂插件可增加按需读取的 SKILL.md，不必为每个子包重复编写 Skill。修改能力声明或包、模块、指南路径后运行 `python3 scripts/plugin_catalog.py --write`，审阅并暂存生成结果。现有维护检查验证暂存区的一致性。语义重复、API 漂移和过时代码仍需审查。详见 [开发规范](../.agents/skills/stepharbor/references/development.md)。
