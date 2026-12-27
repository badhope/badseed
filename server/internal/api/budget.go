package api

import (
	"fmt"
	"sync"
	"time"

	"badseed.local/internal/store"
)

// cstDayStart 返回北京时间今天 0 点。
func cstDayStart() int64 {
	cst := time.FixedZone("CST", 8*3600)
	now := time.Now().In(cst)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, cst).Unix()
}

// budgetBlocked 检查单用户日花费上限与全站日预算；返回给用户看的提示（空串表示未超标）。
func (a *API) budgetBlocked(userID int64, isAdmin bool) string {
	if a.cfg.UserDailyCap <= 0 && a.cfg.GlobalDailyCap <= 0 {
		return ""
	}
	day := cstDayStart()
	userCost, totalCost := a.st.SpendToday(userID, day)
	if a.cfg.GlobalDailyCap > 0 && totalCost >= a.cfg.GlobalDailyCap {
		return fmt.Sprintf("全站今日 AI 预算已用完（¥%.2f），明天 0 点恢复", float64(a.cfg.GlobalDailyCap)/1e6)
	}
	if !isAdmin && a.cfg.UserDailyCap > 0 && userCost >= a.cfg.UserDailyCap {
		return fmt.Sprintf("你今天的 AI 使用上限（¥%.2f）已到，明天 0 点恢复", float64(a.cfg.UserDailyCap)/1e6)
	}
	return ""
}

func (a *API) chargeUsage(userID int64, sessionID, modelID, providerID, route string, pt, ct int) int64 {
	return a.recordUsage(userID, sessionID, modelID, providerID, route, pt, ct, true)
}

func (a *API) recordUsageOnly(userID int64, sessionID, modelID, providerID, route string, pt, ct int) int64 {
	return a.recordUsage(userID, sessionID, modelID, providerID, route, pt, ct, false)
}

// maxPlatformInflight 单用户同时在跑的平台模型请求上限，避免并发请求在额度/余额结算前大量放行。
const maxPlatformInflight = 6

type quotaTracker struct {
	mu        sync.Mutex
	inflight  map[int64]int
	heldMicro map[int64]int64
}

// quoteHoldMicro 估算一次平台模型请求至少需要的余额（输入估算 + 少量输出余量），用于并发发起时的余额冻结。
func (a *API) quoteHoldMicro(modelID string, promptTokens int) int64 {
	price := a.st.GetPrice(modelID)
	if price <= 0 {
		return 0
	}
	if promptTokens < 200 {
		promptTokens = 200
	}
	return int64(promptTokens+600) * price / 1000
}

// reservePlatformQuota 在请求开始前原子地检查免费额度、日预算与并发数，并占用一个在途名额。
// 返回的 release 必须在请求结束（含出错）后调用；paying 表示本次是否按余额扣费。
func (a *API) reservePlatformQuota(u store.User, holdMicro int64) (release func(), paying bool, errMsg string) {
	a.quota.mu.Lock()
	defer a.quota.mu.Unlock()
	if a.quota.inflight == nil {
		a.quota.inflight = map[int64]int{}
	}
	if a.quota.heldMicro == nil {
		a.quota.heldMicro = map[int64]int64{}
	}
	row, _ := a.st.GetUserByID(u.ID)
	isAdmin := row.Role == "admin"
	tier := u.Tier
	if tier == "" {
		tier = row.Tier
	}
	used, _ := a.st.UsageToday(u.ID)
	inflight := a.quota.inflight[u.ID]
	if inflight >= maxPlatformInflight {
		return nil, false, fmt.Sprintf("同时进行的平台模型请求太多了（最多 %d 个），请等上一个结束再试", maxPlatformInflight)
	}
	if msg := a.budgetBlocked(u.ID, isAdmin); msg != "" {
		return nil, false, msg
	}
	if !isAdmin && tier == "free" && used+inflight >= a.cfg.FreeDaily {
		if row.BalanceMicro <= 0 {
			return nil, false, fmt.Sprintf("今天的免费额度（%d 条）用完了，充值或使用兑换码后可以继续", a.cfg.FreeDaily)
		}
		paying = true
	}
	if paying && holdMicro > 0 {
		if row.BalanceMicro-a.quota.heldMicro[u.ID] < holdMicro {
			return nil, false, "余额不足以支付这次按量调用，请先充值；免费额度每天 0 点恢复"
		}
		a.quota.heldMicro[u.ID] += holdMicro
	}
	a.quota.inflight[u.ID] = inflight + 1
	var once sync.Once
	release = func() {
		once.Do(func() {
			a.quota.mu.Lock()
			n := a.quota.inflight[u.ID]
			if n <= 1 {
				delete(a.quota.inflight, u.ID)
			} else {
				a.quota.inflight[u.ID] = n - 1
			}
			if paying && holdMicro > 0 {
				left := a.quota.heldMicro[u.ID] - holdMicro
				if left <= 0 {
					delete(a.quota.heldMicro, u.ID)
				} else {
					a.quota.heldMicro[u.ID] = left
				}
			}
			a.quota.mu.Unlock()
		})
	}
	return release, paying, ""
}

// chargePlatformUsage 统一走资金流水扣费：最多扣到 0，不产生负余额，并记录 consume 流水。
func (a *API) chargePlatformUsage(userID, costMicro int64, refID, modelID string) {
	if costMicro <= 0 || userID <= 0 {
		return
	}
	charged, after, err := a.st.DebitBalance(userID, costMicro, store.LedgerKindConsume, refID, modelID)
	if err == nil && charged > 0 && after == 0 {
		a.notifyUser(userID, "余额已用完：平台模型扣费后余额为 ¥0.00。充值后可继续使用平台模型，或到设置页改用自带 Key。", false)
	}
}

// recordUsage 记录一次平台模型用量；deduct 为 true 时同时从余额扣除（余额不足时不扣成负数）。
func (a *API) recordUsage(userID int64, sessionID, modelID, providerID, route string, pt, ct int, deduct bool) int64 {
	cost := int64(pt+ct) * a.st.GetPrice(modelID) / 1000
	if cost < 0 {
		cost = 0
	}
	if deduct && cost > 0 {
		a.chargePlatformUsage(userID, cost, sessionID, modelID)
	}
	_ = a.st.AddUsageLog(store.UsageLog{UserID: userID, SessionID: sessionID, ModelID: modelID, ProviderID: providerID, PromptTokens: pt, CompletionTokens: ct, CostMicro: cost, Route: route})
	_ = a.st.IncrUsage(userID)
	return cost
}
