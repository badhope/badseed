package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

// resolveUserModel 解析一个明确指定的模型（平台模型或用户自己的模型），并校验视觉能力要求。
func (a *API) resolveUserModel(u store.User, modelID string, needVision bool) (config.Model, *store.UserModel, error) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return config.Model{}, nil, errors.New("未选择模型")
	}
	if m, ok := a.modelByID(modelID); ok {
		if needVision && !m.Vision {
			return config.Model{}, nil, errors.New("模型「" + m.Name + "」不支持看图，请换用支持看图的模型")
		}
		if okAvail, reason := a.modelAvailable(m.ID); !okAvail {
			return config.Model{}, nil, errors.New("模型「" + m.Name + "」当前暂不可用（" + reason + "）")
		}
		return m, nil, nil
	}
	if um, err := a.st.GetUserModel(u.ID, modelID); err == nil {
		if needVision && !um.Vision {
			return config.Model{}, nil, errors.New("模型「" + um.Name + "」未开启「支持看图」，请到设置里勾选或换用视觉模型")
		}
		return config.Model{ID: um.ID, Name: um.Name, Context: um.Context, Vision: um.Vision, Upstream: um.Model}, &um, nil
	}
	return config.Model{}, nil, errors.New("未知模型")
}

// pickAutoUserModel 自动选择时挑一个用户自带模型：平台默认不内置模型，用户添加了自己的模型后，
// 「自动选择」会从这里挑；需要看图的任务优先挑勾了「支持看图」的模型。
func (a *API) pickAutoUserModel(u store.User, needVision bool) (store.UserModel, error) {
	if ums, err := a.st.ListUserModels(u.ID); err == nil {
		// 最近确认额度耗尽/Key 失效的模型先跳过，避免自动选择反复撞同一个坏模型。
		if pick, ok := a.pickHealthyUserModel(ums, needVision); ok {
			return pick, nil
		}
		if len(ums) > 0 {
			if needVision {
				return store.UserModel{}, errors.New("你的视觉模型暂时都用不了（额度不足或鉴权失败）：请到「设置 → 模型与能力」充值、换 Key 或添加新的视觉模型")
			}
			return store.UserModel{}, errors.New("你的模型暂时都用不了（额度不足或鉴权失败）：请到「设置 → 模型与能力」检查 Key 与余额")
		}
	}
	if needVision {
		return store.UserModel{}, errors.New("还没有可用的视觉模型：请先到「设置 → 模型与能力」添加支持看图的模型，或勾选「支持看图」")
	}
	return store.UserModel{}, errors.New("还没有可用模型：请先到「设置 → 模型与能力」添加自己的模型（接口地址和 Key）")
}

// preferredBackgroundModel 后台/辅助任务选模型：明确指定就照指定的；没指定（auto/空）时优先用户自带模型，
// 这样普通用户只要填了自己的 Key，记忆抽取、OCR、定时简报等辅助功能也不会消耗平台额度或被平台额度卡住；
// 没配自带模型时回落到平台模型（视觉任务选视觉模型，文本任务选轻量文本模型）。
func (a *API) preferredBackgroundModel(u store.User, explicit string, needVision bool) (config.Model, *store.UserModel, error) {
	explicit = strings.TrimSpace(explicit)
	if explicit != "" && explicit != "auto" {
		return a.resolveUserModel(u, explicit, needVision)
	}
	if ums, err := a.st.ListUserModels(u.ID); err == nil {
		// 纯文本辅助任务（提取题目、意图、记忆等）先用健康且不贵的纯文本模型：
		// 视觉模型首字慢（十几到几十秒），外部网关有 30 秒超时，纯文本模型通常几秒就能返回。
		if !needVision {
			for _, um := range ums {
				if um.Vision || strings.TrimSpace(um.BaseURL) == "" || strings.TrimSpace(um.Model) == "" || !a.ownModelHealthy(um.ID) {
					continue
				}
				m := config.Model{ID: um.ID, Name: um.Name, Context: um.Context, Vision: um.Vision, Upstream: um.Model}
				return m, &um, nil
			}
		}
		if um, ok := a.pickHealthyUserModel(ums, needVision); ok {
			m := config.Model{ID: um.ID, Name: um.Name, Context: um.Context, Vision: um.Vision, Upstream: um.Model}
			return m, &um, nil
		}
	}
	if needVision {
		if m, ok := a.ocrModel(); ok {
			if avail, reason := a.modelAvailable(m.ID); !avail {
				why := reason
				if why == "" {
					why = "通道暂不可用"
				}
				return config.Model{}, nil, fmt.Errorf("视觉模型「%s」当前暂不可用（%s），请在「设置 → 模型与能力」里添加自己的视觉模型后重试", m.Name, why)
			}
			return m, nil, nil
		}
		return config.Model{}, nil, errors.New("当前没有可用的视觉模型，请在「设置 → 模型与能力」里添加支持看图的模型，或勾选「支持看图」")
	}
	if len(a.autoModelList()) == 0 {
		return config.Model{}, nil, errors.New("还没有可用模型：请先到「设置 → 模型与能力」添加自己的模型（接口地址和 Key）")
	}
	m := a.modelForTask("fast")
	if m.ID == "" && len(a.cfg.Models) > 0 {
		m = a.cfg.Models[0]
	}
	if m.ID == "" {
		return config.Model{}, nil, errors.New("还没有可用模型：请先到「设置 → 模型与能力」添加自己的模型（接口地址和 Key）")
	}
	return m, nil, nil
}

func ownAgentModel(m config.Model, own *store.UserModel) agentModel {
	if own == nil {
		return agentModel{ID: m.ID, Name: m.Name, Upstream: m.Upstream, Context: m.Context, Vision: m.Vision}
	}
	upstream := m.Upstream
	if upstream == "" {
		upstream = own.Model
	}
	return agentModel{ID: m.ID, Name: m.Name, Upstream: upstream, Context: m.Context, Vision: m.Vision, Own: true, BaseURL: own.BaseURL, Key: own.Key}
}

// completeForUser 统一非流式调用：用户自带模型直接走他的地址和 Key，平台模型走平台通道候选链。
func (a *API) completeForUser(ctx context.Context, m config.Model, own *store.UserModel, msgs []map[string]any) (string, upstreamUsage, string, error) {
	if own != nil {
		var b strings.Builder
		// 推理模型会先流出一长段 reasoning_content 再给正文；这里的回调不收集思考内容，
		// 但必须非 nil，否则首字看门狗会把「正在思考」误判成上游没响应。
		_, usage, err := a.streamOrComplete(ctx, store.Provider{ID: "own", Name: "我的模型", BaseURL: own.BaseURL, Keys: []string{own.Key}}, own.Key, m, msgs, func(d string) { b.WriteString(d) }, func(string) {}, 180*time.Second)
		a.markOwnModelDown(own.ID, err)
		return strings.TrimSpace(b.String()), usage, "own", err
	}
	out, err := a.complete(ctx, m, msgs)
	return out, upstreamUsage{}, "", err
}

// friendlyOwnModelStreamError 把「用户自带模型」的调用失败翻成能自己动手修的一句话，
// 覆盖最常见的五类原因：地址不通、Key 无效、模型 ID 不对、参数不兼容、上游太慢。
func friendlyOwnModelStreamError(err error) string {
	if err == nil {
		return "你的模型没有返回内容，请稍后重试"
	}
	s := strings.TrimSpace(err.Error())
	low := strings.ToLower(s)
	status := 0
	if strings.HasPrefix(low, "upstream ") {
		fmt.Sscanf(low, "upstream %d", &status)
	}
	switch {
	// 先判额度：很多中转站额度用完时返回 403 + insufficient_quota / “余额不足”，
	// 若按 403 直接归为鉴权失败，会让用户白折腾 Key。
	case status == 429 || status == 402 || strings.Contains(low, "insufficient_quota") || strings.Contains(low, "quota") || strings.Contains(low, "rate limit") || strings.Contains(s, "额度") || strings.Contains(s, "余额"):
		return "你的模型接口提示额度不足或请求太频繁：请到该平台确认余额与限流，稍后再试。"
	case status == 401 || status == 403 || strings.Contains(low, "unauthorized") || strings.Contains(low, "invalid api key") || strings.Contains(low, "authentication"):
		return "你的模型接口鉴权失败：请检查 API Key 是否正确、是否已过期，以及有没有这个模型的权限。"
	case status == 404 || strings.Contains(low, "model_not_found") || strings.Contains(low, "does not exist"):
		return "你的模型接口地址或模型 ID 不对：接口地址通常要以 /v1 结尾，模型 ID 要和平台上的名称完全一致。"
	case status == 400 || status == 422:
		return "你的模型接口拒绝了这次请求（参数不兼容）：请确认该模型支持标准对话接口（/chat/completions），必要时在模型设置里关掉不支持的参数。"
	case status >= 500:
		return "你的模型接口暂时不可用（HTTP " + fmt.Sprint(status) + "），等一会儿再试。"
	case strings.Contains(low, "deadline exceeded") || strings.Contains(low, "timeout") || strings.Contains(low, "没有在限定时间内"):
		return "你的模型长时间没有返回内容（已自动改用非流式重试仍超时）：可能是模型太慢或网关不太稳定，稍后再试或换一个更快的模型。"
	case strings.Contains(low, "没有返回流式内容") || strings.Contains(low, "connection termination") || strings.Contains(low, "disconnect"):
		return "你的模型网关这次没有正常返回内容（流式和非流式都失败了）：常见于图片太大或网关临时断连，换张小一点的图、稍后再试或换一个模型。"
	case strings.Contains(low, "no such host") || strings.Contains(low, "connection refused") || strings.Contains(low, "dial tcp") || strings.Contains(low, "tls") || strings.Contains(low, "certificate"):
		return "连不上你的模型接口：请检查接口地址是否公网可访问、是否写了 https。"
	}
	if status > 0 {
		return "你的模型接口返回异常（HTTP " + fmt.Sprint(status) + "），请检查地址、模型 ID 与 Key。"
	}
	return "你的模型暂时没能返回内容，请检查地址、模型 ID 与 Key 后重试。"
}
