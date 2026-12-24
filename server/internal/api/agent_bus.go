package api

import "sync"

// agentEventBus 是进程内任务变更通知总线：数据库仍是唯一事实来源，
// 存储层与实时文本在写入后通过它唤醒对应的 SSE 连接，避免固定 500ms 轮询。
type agentEventBus struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
}

func newAgentEventBus() *agentEventBus {
	return &agentEventBus{subs: map[string]map[chan struct{}]struct{}{}}
}

func (b *agentEventBus) subscribe(taskID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	if b.subs[taskID] == nil {
		b.subs[taskID] = map[chan struct{}]struct{}{}
	}
	b.subs[taskID][ch] = struct{}{}
	b.mu.Unlock()
	cancel := func() {
		b.mu.Lock()
		if set := b.subs[taskID]; set != nil {
			delete(set, ch)
			if len(set) == 0 {
				delete(b.subs, taskID)
			}
		}
		b.mu.Unlock()
	}
	return ch, cancel
}

func (b *agentEventBus) notify(taskID string) {
	if b == nil || taskID == "" {
		return
	}
	b.mu.Lock()
	for ch := range b.subs[taskID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	b.mu.Unlock()
}

func (a *API) notifyAgentChange(taskID string) {
	if a != nil && a.agentBus != nil {
		a.agentBus.notify(taskID)
	}
}
