package badseed

import "context"

// Do 允许调用方复用 SDK 的基础地址、Bearer 鉴权、超时与统一 APIError 处理，访问新增的 REST 端点。
// CLI、app-server 与外部脚本可以借此共享同一套错误分类，而不用在客户端里复制 HTTP 逻辑。
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	return c.do(ctx, method, path, body, out)
}
