package api

import (
	"net/http"

	"badseed.local/internal/apispec"
)

// handleOpenAPISpec 公开提供与 docs/openapi.json 同源的 OpenAPI 3.1 契约。
func (a *API) handleOpenAPISpec(w http.ResponseWriter, r *http.Request) {
	raw, err := apispec.SpecJSON()
	if err != nil {
		writeErr(w, 500, "OpenAPI 文档生成失败")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(raw)
}
