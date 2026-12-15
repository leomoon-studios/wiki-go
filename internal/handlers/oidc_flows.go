package handlers

import (
	"math"
	"time"
)

const (
	oidcStartBurst     = 10
	oidcStartRefill    = 10 * time.Second
	oidcMaxClients     = 4096
	oidcMaxClientFlows = 10
)

type oidcAdmission struct {
	tokens float64
	last   time.Time
}

var oidcAdmissions = map[string]oidcAdmission{}
var oidcFlowSequence uint64

// Admission happens before discovery and never evicts active limiter buckets:
// cycling client addresses cannot reset another client's exhausted budget.
func allowOIDCStart(client string, now time.Time) (bool, int) {
	oidcMu.Lock()
	defer oidcMu.Unlock()
	for key, b := range oidcAdmissions {
		if now.Sub(b.last) >= oidcFlowTTL {
			delete(oidcAdmissions, key)
		}
	}
	b, exists := oidcAdmissions[client]
	if !exists {
		if len(oidcAdmissions) >= oidcMaxClients {
			return false, 10
		}
		b = oidcAdmission{tokens: oidcStartBurst, last: now}
	}
	b.tokens = math.Min(oidcStartBurst, b.tokens+now.Sub(b.last).Seconds()/oidcStartRefill.Seconds())
	b.last = now
	if b.tokens < 1 {
		oidcAdmissions[client] = b
		return false, max(1, int(math.Ceil((1-b.tokens)*oidcStartRefill.Seconds())))
	}
	b.tokens--
	oidcAdmissions[client] = b
	return true, 0
}

// Insert only a flow for which a cookie and provider redirect can be issued.
// Supersession requires possession of the previous unpredictable state cookie.
func storeOIDCFlow(state string, f oidcFlow, previous string, now time.Time) bool {
	oidcMu.Lock()
	defer oidcMu.Unlock()
	for key, v := range oidcFlows {
		if !now.Before(v.expires) {
			delete(oidcFlows, key)
		}
	}
	count := 0
	for key, v := range oidcFlows {
		if v.client == f.client && key != previous {
			count++
		}
	}
	if count >= oidcMaxClientFlows {
		return false
	}
	delete(oidcFlows, previous)
	if len(oidcFlows) >= oidcMaxFlows {
		oldest := ""
		order := ^uint64(0)
		for key, v := range oidcFlows {
			if oldest == "" || v.order < order || v.order == order && key < oldest {
				oldest, order = key, v.order
			}
		}
		delete(oidcFlows, oldest)
	}
	oidcFlowSequence++
	f.order = oidcFlowSequence
	oidcFlows[state] = f
	return true
}

func takeOIDCFlow(state string) (oidcFlow, bool) {
	oidcMu.Lock()
	defer oidcMu.Unlock()
	f, ok := oidcFlows[state]
	delete(oidcFlows, state)
	if !ok || !time.Now().Before(f.expires) {
		return oidcFlow{}, false
	}
	return f, true
}
