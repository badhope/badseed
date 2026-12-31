package acpserver

import (
	"context"
	"strings"

	"github.com/coder/acp-go-sdk"
)

const (
	configIDModel     = "model"
	configIDReasoning = "reasoning"
)

// applyConfigOptions 应用 session/new / session/resume 的初始配置项。
// 按 ACP 规范，未知 id、类型不匹配或非法值直接忽略，不阻断会话创建/恢复。
func (a *agent) applyConfigOptions(ctx context.Context, s *sessionState, options []acp.InitialSessionConfigOption) {
	for _, opt := range options {
		if opt.ValueId == nil {
			continue
		}
		value := strings.TrimSpace(string(opt.ValueId.Value))
		if value == "" {
			continue
		}
		switch strings.TrimSpace(string(opt.ValueId.ConfigId)) {
		case configIDModel:
			if value == "auto" {
				s.model = ""
			} else if a.modelExists(ctx, value) {
				s.model = value
			}
		case configIDReasoning:
			if value == "auto" {
				s.reasoning = ""
			} else if reasoning := normalizeReasoning(value); reasoning != "" {
				s.reasoning = reasoning
			}
		}
	}
}

// SetSessionConfigOption 更新会话配置（model / reasoning），返回完整配置项集合并广播更新通知。
func (a *agent) SetSessionConfigOption(ctx context.Context, params acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	if params.ValueId == nil {
		return acp.SetSessionConfigOptionResponse{}, acp.NewInvalidParams("仅支持字符串取值的选择型配置项")
	}
	sessionID := strings.TrimSpace(string(params.ValueId.SessionId))
	configID := strings.TrimSpace(string(params.ValueId.ConfigId))
	value := strings.TrimSpace(string(params.ValueId.Value))
	s := a.getSession(sessionID)
	if s == nil {
		return acp.SetSessionConfigOptionResponse{}, sessionNotFound(params.ValueId.SessionId)
	}
	switch configID {
	case configIDModel:
		if value != "auto" && !a.modelExists(ctx, value) {
			return acp.SetSessionConfigOptionResponse{}, acp.NewInvalidParams("未知或不可用的模型：" + value)
		}
		if value == "auto" {
			value = ""
		}
		a.mu.Lock()
		s.model = value
		a.mu.Unlock()
	case configIDReasoning:
		reasoning := normalizeReasoning(value)
		if value != "auto" && reasoning == "" {
			return acp.SetSessionConfigOptionResponse{}, acp.NewInvalidParams("不支持的推理档位：" + value)
		}
		a.mu.Lock()
		s.reasoning = reasoning
		a.mu.Unlock()
	default:
		return acp.SetSessionConfigOptionResponse{}, acp.NewInvalidParams("未知配置项：" + configID)
	}

	options := a.buildConfigOptions(ctx, s)
	if err := a.sendUpdate(ctx, s, acp.SessionUpdate{
		ConfigOptionUpdate: &acp.SessionConfigOptionUpdate{ConfigOptions: options},
	}); err != nil {
		return acp.SetSessionConfigOptionResponse{}, mapErr(err)
	}
	return acp.SetSessionConfigOptionResponse{ConfigOptions: options}, nil
}

// modelExists 通过服务端模型列表核验模型 ID；"auto" 由调用方单独放行。
func (a *agent) modelExists(ctx context.Context, id string) bool {
	models, err := a.client.ListModels(ctx)
	if err != nil {
		return false
	}
	for _, m := range models {
		if m.ID == id {
			return true
		}
	}
	return false
}

func normalizeReasoning(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "auto" || value == "" {
		return ""
	}
	if !validReasoning(value) {
		return ""
	}
	return value
}

// buildConfigOptions 组装 model 与 reasoning 两个选择型配置项。
// 模型列表拉取失败时仍保留 auto 与当前已选模型，保证会话可用。
func (a *agent) buildConfigOptions(ctx context.Context, s *sessionState) []acp.SessionConfigOption {
	a.mu.Lock()
	currentModel := s.model
	currentReasoning := s.reasoning
	a.mu.Unlock()
	if currentModel == "" {
		currentModel = "auto"
	}
	if currentReasoning == "" {
		currentReasoning = "auto"
	}

	modelOption := acp.SessionConfigSelectOption{Name: "自动选择", Value: "auto"}
	modelChoices := acp.SessionConfigSelectOptionsUngrouped{modelOption}
	seen := map[string]bool{"auto": true}
	if models, err := a.client.ListModels(ctx); err == nil {
		for _, m := range models {
			id := strings.TrimSpace(m.ID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			name := strings.TrimSpace(m.Name)
			if name == "" {
				name = id
			}
			modelChoices = append(modelChoices, acp.SessionConfigSelectOption{Name: name, Value: acp.SessionConfigValueId(id)})
		}
	}
	if !seen[currentModel] {
		modelChoices = append(modelChoices, acp.SessionConfigSelectOption{Name: currentModel, Value: acp.SessionConfigValueId(currentModel)})
	}

	modelCategory := acp.SessionConfigOptionCategoryModel
	reasoningCategory := acp.SessionConfigOptionCategoryThoughtLevel
	reasoningChoices := acp.SessionConfigSelectOptionsUngrouped{
		{Name: "自动", Value: "auto"},
		{Name: "低", Value: "low"},
		{Name: "中", Value: "medium"},
		{Name: "高", Value: "high"},
	}
	return []acp.SessionConfigOption{
		{Select: &acp.SessionConfigOptionSelect{
			Type:         "select",
			Id:           configIDModel,
			Name:         "模型",
			Description:  acp.Ptr("本会话使用的模型；自动选择由服务端按健康度挑选"),
			CurrentValue: acp.SessionConfigValueId(currentModel),
			Options:      acp.SessionConfigSelectOptions{Ungrouped: &modelChoices},
			Category:     &modelCategory,
		}},
		{Select: &acp.SessionConfigOptionSelect{
			Type:         "select",
			Id:           configIDReasoning,
			Name:         "推理档位",
			Description:  acp.Ptr("模型思考深度；自动沿用服务端默认配置"),
			CurrentValue: acp.SessionConfigValueId(currentReasoning),
			Options:      acp.SessionConfigSelectOptions{Ungrouped: &reasoningChoices},
			Category:     &reasoningCategory,
		}},
	}
}
