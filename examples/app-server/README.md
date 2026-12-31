# app-server 最小客户端

`badseed-cli app-server` 通过标准输入/输出跑换行分隔 JSON-RPC 2.0（协议名 `badseed.app-server.v1`），不依赖私有 SDK：

```bash
BADSEED_URL="https://bs.badhope.top" BADSEED_TOKEN="bsk_..." \
  node examples/app-server/minimal-client.mjs "检查当前工作区的测试"
```

示例演示 `initialize → task.create → task.get → shutdown` 与 `task.update / task.finished` 通知。完整方法与参数见 `server/internal/appserver` 及其测试；需要审批时调用 `task.approve`，等待确认期间可继续用 `task.get` 轮询。
