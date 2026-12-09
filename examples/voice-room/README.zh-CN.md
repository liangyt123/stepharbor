# 语音房

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

推荐房间，原子预留兼容配对和两个座位，等待双方加入，离开时释放容量并发放积分。

## 架构

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-voice-room.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example voice-room`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。


**复用模块：** matching, workflow, queue/gorm, HTTP callbacks.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go run ./examples/voice-room
go test -race ./examples/voice-room
```

本地服务监听 127.0.0.1:8091，VOICE_ROOM_DB 可指定 SQLite 文件。每次匹配使用新 ID，同 ID 同参数返回已有会话。30 秒内加入，双方加入后 active；任一方离开释放座位并各发 10 积分一次。待加入状态可取消或等待超时。使用同数据库重启。实际配对对象以响应为准。

### 详细命令

按顺序执行以下命令，服务与客户端使用不同终端。根据日志和响应替换示例 ID、key 或地址。

```sh
base=http://127.0.0.1:8091
curl -fsS "$base/rooms?speaker=lin"
curl -fsS "$base/matches" -H 'Content-Type: application/json' \
  -d '{"id":"demo-1","room":"quiet","speaker":"lin"}'
```

```sh
for speaker in lin riley; do
  curl -fsS "$base/sessions/demo-1/join" -H 'Content-Type: application/json' \
    -d "{\"speaker\":\"$speaker\"}"
done
curl -fsS "$base/sessions/demo-1"
```

```sh
curl -fsS "$base/sessions/demo-1/leave" -H 'Content-Type: application/json' \
  -d '{"speaker":"lin"}'
curl -fsS "$base/speakers/lin/points"
```

## 预期结果

测试覆盖并发预留、重复请求、取消、超时与重启。

## 能力边界

模拟媒体事件，不包含真实音频传输。

## 运行时与退出契约

Lifecycle Group 统一监督 Worker 与 HTTP 服务；服务异常触发取消，所有组件退出后再关闭数据库。

服务入口通过 Engine 注册工作流和 HTTP 服务。会话准入保留底层事务：配对、座位预留和任务入队必须使用原有任务 ID 原子提交。
