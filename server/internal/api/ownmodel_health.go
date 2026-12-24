package api

import (
	"strings"
	"time"

	"badseed.local/internal/store"
)

// 用户自带模型失败后的“冷却期”：只对明确的额度耗尽 / Key 失效 / 模型不存在生效，
// 网络抖动或超时不记，避免把偶尔慢的模型永久踢出自动队列。
// 明确手动选中某个模型时不受影响；过了冷却期自动选择会重新尝试它。
const ownModelCooldown = 10 * time.Minute

func ownModelFatal(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, k := range []string{
		"insufficient_quota", "quota", "rate limit", "余额", "额度", "too many requests",
		"401", "403", "unauthorized", "forbidden", "invalid api key",
		"model_not_found", "does not exist",
	} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// markOwnModelDown 记录用户自带模型的确切故障，让「自动选择」先跳过它。
func (a *API) markOwnModelDown(id string, err error) {
	if a == nil || id == "" || !ownModelFatal(err) {
		return
	}
	a.ownDownMu.Lock()
	if a.ownDown == nil {
		a.ownDown = map[string]time.Time{}
	}
	a.ownDown[id] = time.Now().Add(ownModelCooldown)
	a.ownDownMu.Unlock()
}

// ownModelHealthy 返回该用户模型当前是否可被自动选择（未在冷却期内）。
func (a *API) ownModelHealthy(id string) bool {
	if a == nil || id == "" {
		return true
	}
	a.ownDownMu.Lock()
	defer a.ownDownMu.Unlock()
	until, ok := a.ownDown[id]
	if !ok {
		return true
	}
	if time.Now().After(until) {
		delete(a.ownDown, id)
		return true
	}
	return false
}

// pickHealthyUserModel 按展示顺序挑第一个可用（未在冷却期）的用户模型；needVision 时只挑可看图的。
func (a *API) pickHealthyUserModel(ums []store.UserModel, needVision bool) (store.UserModel, bool) {
	for _, um := range ums {
		if um.BaseURL == "" || um.Model == "" || !a.ownModelHealthy(um.ID) {
			continue
		}
		if needVision && !um.Vision {
			continue
		}
		return um, true
	}
	return store.UserModel{}, false
}
