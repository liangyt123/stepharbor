# 支付工作流

[English](README.md)

通过模拟支付渠道学习可靠的支付编排。不涉及真实资金、银行卡或支付凭证。

```sh
go run ./examples/payment
go test -v ./examples/payment
```

需要 Go 1.24+、CGO 和 C 编译器。

## 业务流程

```mermaid
flowchart TD
  A[校验订单] --> B[幂等提交渠道]
  B --> C[持久化等待]
  C --> D[回调或超时]
  D --> E[查询渠道真实状态]
  E -->|已支付| F[事务提交账本与结果]
  E -->|仍待支付| G[结果未知]
  G --> H[独立对账任务]
  H --> E
  F --> I[独立退款工作流]
```

商户与模拟渠道分别使用 SQLite 文件。业务层定义金额、身份、支付状态和累计退款上限；StepHarbor 提供持久化等待、任务执行、恢复以及与 SQL 账本写入的原子终态提交。回调只是唤醒信号，不是支付成功的证明。超时不会直接判定失败或重新扣款。

## 阅读顺序

- `main.go`：创建数据库、绑定三个工作流，执行正常支付、超时对账、部分退款和剩余金额退款。
- `payment.go`：校验、异步等待、查询及独立对账。
- `provider.go`：模拟渠道、持久化幂等标识、不可逆终态和退款上限。
- `ledger.go`：唯一收据、同一 SQL 事务内写入账本与工作流终态。
- `refund.go`：独立退款任务，稳定退款 ID。
- `payment_test.go`：真实 SQLite 集成测试，包括重启、重复渠道请求、重复对账及超额退款拒绝。

预期输出：

```text
Payment: paid
Timeout: unknown
Reconciliation: paid
Refund: 2500 minor units
Refund: 7500 minor units
Journal: 4 entries; net=5000 minor units
Payment demo complete
```

## 边界

这是教学示例，不是生产支付系统。金额使用 USD 最小货币单位整数。账本仅为单式收据日志，不是复式会计账本。对账由示例显式提交，不包含定时扫描；未知结果可用新的对账任务 ID 再查询。模拟渠道进程内串行化写入，真实渠道必须提供持久幂等和并发约束。生产系统还需要订单授权、风控、验签、防重放、对账调度、审计、独立账务与可靠通知。退款与扣款的外部副作用不能由本地事务撤销。取消渠道支付与取消工作流不是同一件事。重启测试是应用关闭后重新打开，不是强杀故障注入。
