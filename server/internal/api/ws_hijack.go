package api

import (
	"bufio"
	"errors"
	"net"
	"net/http"
)

// Hijack 让 WebSocket 升级可以穿透统一的状态记录/可观测性包装器。
func (s *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := s.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("当前连接不支持 WebSocket 升级")
}
