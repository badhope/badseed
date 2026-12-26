package api

import (
	"net/http"
	"net/url"
	"strings"

	"badseed.local/internal/router"
	"badseed.local/internal/store"
)

// modelSource 描述一个模型到底来自哪里：本账号自己配置的连接，还是平台/管理员通道。
// 只展示来源名与主机名，绝不返回完整接口路径、Key 或任何密钥。
type modelSource struct {
	Kind     string `json:"kind"`               // own | platform
	Label    string `json:"label"`              // 展示用来源名
	Host     string `json:"host,omitempty"`     // 自己的连接域名（已不含路径）
	Provider string `json:"provider,omitempty"` // 平台通道名
}

// autoModelInfo 告诉前端/账号页「自动选择」此刻实际会用哪些来源，避免只有一个含糊的“自动”。
type autoModelInfo struct {
	Mode          string          `json:"mode"` // own | platform | none
	Label         string          `json:"label"`
	Summary       string          `json:"summary"`
	Count         int             `json:"count"`
	TextModelID   string          `json:"text_model_id,omitempty"`
	VisionModelID string          `json:"vision_model_id,omitempty"`
	Models        []autoModelItem `json:"models"`
	Routes        []autoRouteItem `json:"routes"`
}

// autoRouteItem 把「自动选择」按任务档位的实际走向摊开，避免只有一个含糊的总称。
type autoRouteItem struct {
	Task      string `json:"task"` // fast | smart | vision
	Label     string `json:"label"`
	ModelID   string `json:"model_id,omitempty"`
	ModelName string `json:"model_name,omitempty"`
	Ready     bool   `json:"ready"`
	Note      string `json:"note"`
}

type autoModelItem struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Vision  bool        `json:"vision"`
	Ready   bool        `json:"ready"`
	Source  modelSource `json:"source"`
	Current bool        `json:"current,omitempty"` // 是否会被纯文本任务自动选中
}

func urlHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func ownModelSource(um store.UserModel) modelSource {
	host := urlHost(um.BaseURL)
	label := "我的连接"
	if host != "" {
		label = "我的连接 · " + host
	}
	return modelSource{Kind: "own", Label: label, Host: host}
}

func platformModelSource(ps []store.Provider) modelSource {
	if len(ps) > 0 && strings.TrimSpace(ps[0].Name) != "" {
		name := strings.TrimSpace(ps[0].Name)
		return modelSource{Kind: "platform", Label: "平台通道 · " + name, Provider: name}
	}
	return modelSource{Kind: "platform", Label: "平台通道"}
}

func (a *API) modelsAutoInfo(u store.User, ums []store.UserModel) autoModelInfo {
	info := autoModelInfo{Models: []autoModelItem{}, Routes: []autoRouteItem{}}
	if len(a.cfg.Models) > 0 {
		all := a.autoModelList()
		info.Mode = "platform"
		info.Label = "平台通道"
		info.Summary = "「自动选择」按任务从平台提供的模型通道里挑选；某个通道不可用时会自动换下一个。"
		textPick := a.modelForTask(router.Fast)
		smartPick := a.modelForTask(router.Smart)
		visionPick := a.modelForTask(router.Vision)
		info.TextModelID = textPick.ID
		if visionPick.Vision {
			info.VisionModelID = visionPick.ID
		}
		textReady, _ := a.modelAvailable(textPick.ID)
		visionReady := visionPick.Vision
		if visionReady {
			visionReady, _ = a.modelAvailable(visionPick.ID)
		}
		info.Routes = []autoRouteItem{
			{Task: "fast", Label: "快速对话", ModelID: textPick.ID, ModelName: textPick.Name, Ready: textPick.ID != "" && textReady, Note: "问候、短问答、润色与标题等轻任务"},
			{Task: "smart", Label: "深度思考", ModelID: smartPick.ID, ModelName: smartPick.Name, Ready: smartPick.ID != "" && textReady, Note: "分析、写作、代码与需要推理的长问题"},
			{Task: "vision", Label: "看图理解", ModelID: visionPick.ID, ModelName: visionPick.Name, Ready: visionPick.ID != "" && visionReady, Note: "带图片、截图或扫描件时优先视觉模型"},
		}
		for _, m := range all {
			ps, _ := a.st.ProvidersForModel(m.ID)
			if len(ps) == 0 && a.cfg.UpstreamBase != "" {
				ps = []store.Provider{{Name: "默认通道"}}
			}
			ok, _ := a.modelAvailable(m.ID)
			info.Models = append(info.Models, autoModelItem{
				ID: m.ID, Name: m.Name, Vision: m.Vision, Ready: ok,
				Source: platformModelSource(ps), Current: m.ID == textPick.ID,
			})
		}
		info.Count = len(info.Models)
		return info
	}
	if len(ums) > 0 {
		info.Mode = "own"
		info.Label = "我的模型"
		info.Summary = "平台没有内置模型；「自动选择」只从你本账号添加的模型里按任务挑（看图优先视觉模型，异常模型会暂时跳过）。"
		textPick, _ := a.pickHealthyUserModel(ums, false)
		visionPick, hasVision := a.pickHealthyUserModel(ums, true)
		info.TextModelID = textPick.ID
		if hasVision {
			info.VisionModelID = visionPick.ID
		}
		textReady := textPick.ID != "" && strings.TrimSpace(textPick.BaseURL) != "" && a.ownModelHealthy(textPick.ID)
		visionReady := hasVision && visionPick.ID != "" && strings.TrimSpace(visionPick.BaseURL) != "" && a.ownModelHealthy(visionPick.ID)
		info.Routes = []autoRouteItem{
			{Task: "fast", Label: "快速对话", ModelID: textPick.ID, ModelName: textPick.Name, Ready: textReady, Note: "问候、短问答、润色与标题等轻任务"},
			{Task: "smart", Label: "深度思考", ModelID: textPick.ID, ModelName: textPick.Name, Ready: textReady, Note: "分析、写作、代码与需要推理的长问题"},
			{Task: "vision", Label: "看图理解", ModelID: visionPick.ID, ModelName: visionPick.Name, Ready: visionReady, Note: "带图片、截图或扫描件时优先视觉模型"},
		}
		for _, um := range ums {
			ready := strings.TrimSpace(um.BaseURL) != "" && strings.TrimSpace(um.Model) != "" && a.ownModelHealthy(um.ID)
			info.Models = append(info.Models, autoModelItem{
				ID: um.ID, Name: um.Name, Vision: um.Vision, Ready: ready,
				Source: ownModelSource(um), Current: um.ID == textPick.ID,
			})
		}
		info.Count = len(info.Models)
		return info
	}
	info.Mode = "none"
	info.Label = "未配置来源"
	info.Summary = "本账号还没有配置模型来源。平台不内置模型，请到「设置 → 模型与能力」自己填写接口地址和 Key。"
	return info
}

// handleGetChatModelPref 返回本账号上次选择的模型（按账号保存在 user_prefs，账号之间互不影响）。
func (a *API) handleGetChatModelPref(w http.ResponseWriter, r *http.Request, u store.User) {
	m := strings.TrimSpace(a.st.GetPref(u.ID, "chat_model"))
	if m == "" {
		m = "auto"
	}
	writeJSON(w, 200, map[string]any{"model": m})
}

// handleSetChatModelPref 记住本账号选择的模型；只接受 auto、平台模型或本账号自己的模型。
func (a *API) handleSetChatModelPref(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Model string `json:"model"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	id := strings.TrimSpace(in.Model)
	if id == "" {
		id = "auto"
	}
	if id != "auto" {
		if _, ok := a.modelByID(id); !ok {
			if _, err := a.st.GetUserModel(u.ID, id); err != nil {
				writeErr(w, 400, "本账号没有这个模型")
				return
			}
		}
	}
	if err := a.st.SetPref(u.ID, "chat_model", id); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "model": id})
}
