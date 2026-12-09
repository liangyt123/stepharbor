# 支付服务

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-payment.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example payment`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。

[English](README.md)

启动本地模拟支付服务。初始化独立的商户与模拟渠道数据库，不主动扣款或退款。PAYMENT_DIR 指定持久化目录。

```sh
go run ./examples/payment
curl -fsS http://127.0.0.1:8094/payments -H 'Content-Type: application/json' -d '{"id":"p1","amount":10000,"currency":"USD"}'
# 若模拟渠道尚未收到请求，返回 404 时可重试。
curl -fsS http://127.0.0.1:8094/demo/channel/p1/decision -H 'Content-Type: application/json' -d '{"status":"paid"}'
curl -fsS http://127.0.0.1:8094/payments/p1
curl -fsS http://127.0.0.1:8094/refunds -H 'Content-Type: application/json' -d '{"id":"r1","orderId":"p1","amount":2500}'
curl -fsS http://127.0.0.1:8094/refunds/r1
go test -v ./examples/payment
```

POST /reconciliations 接收 ID 和 orderId，GET /reconciliations/{id} 查询结果，仅核对渠道而不重新扣款。提交时请求身份与任务原子入队，返回 202，冲突重试被拒绝。查询未完成返回 202，终态返回 200。渠道决定不可逆并独立持久化；callbackAccepted=false 时应查询结果或发起对账。金额使用美元最小货币单位。回调只负责唤醒，不代表结算成功。

HTTP 测试验证提交、重复请求、模拟渠道回调、退款和对账；原有超时和重启场景保留在测试中。仅本地模拟服务，无真实资金、生产鉴权或复式会计。
