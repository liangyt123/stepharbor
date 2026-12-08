# 配置插件

[English](README.md)

可选、仅在启动时加载配置。插件不管理 App、存储、调度、热更新、远程配置中心或密钥存储。业务定义自己的结构体，校验后将字段映射到现有 Storage preset 和 stepharbor.Config。参见[独立消费方示例](../../testdata/downstream/main.go)。

调用 config.Load(path, config.Options[Settings]{...})。Defaults 创建新值，配置文件覆盖默认值，env 标签再覆盖文件，Validate 最后校验。空路径表示只使用环境变量。Environment 为 nil 时读取进程环境；非 nil map 是隔离快照，空 map 禁用覆盖。使用普通 json/yaml/env 标签；不要使用 envDefault（默认值统一由工厂管理）、file/unset/expand 标签选项或绕过字段校验的自定义解码器。可变 map、slice、指针必须由工厂新建。

只加载可信部署配置；支持 .json/.yaml/.yml，文件最多 1 MiB，仅允许一个文档。未知结构体字段和无效类型被拒绝；YAML 拒绝重复键，JSON 遵循 Go 标准库重复键语义，请勿使用重复键。显式零值和 false 不会被默认值覆盖。错误按失败阶段分类，不返回原始解析器错误或配置值；不要打印配置对象。密钥由部署系统注入，不提交 Git。业务约束由 Validate 负责。

复用 encoding/json、go.yaml.in/yaml/v3 和 caarlos0/env/v11，不自行实现解析引擎。现有 goccy/go-yaml v1.18.0 严格模式存在 inline map panic（issue #810），因此选用维护中的 YAML v3 模块。核心不依赖配置插件。当前为实验能力，待实际消费方 CI 验收。
