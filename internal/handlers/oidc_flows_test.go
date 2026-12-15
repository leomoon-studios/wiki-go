package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func resetOIDCFlowStore(t *testing.T) {
	t.Helper()
	oidcMu.Lock()
	oidcFlows = map[string]oidcFlow{}
	oidcAdmissions = map[string]oidcAdmission{}
	oidcFlowSequence = 0
	oidcMu.Unlock()
}

func TestOIDCFlowCapacityAndExpiry(t *testing.T) {
	resetOIDCFlowStore(t)
	now := time.Now()
	for i := 0; i < oidcMaxFlows; i++ {
		if !storeOIDCFlow(fmt.Sprint(i), oidcFlow{client: fmt.Sprint(i), expires: now.Add(time.Minute)}, "", now) {
			t.Fatal("insert denied")
		}
	}
	if !storeOIDCFlow("new", oidcFlow{client: "new", expires: now.Add(time.Minute)}, "", now) {
		t.Fatal("new client denied at capacity")
	}
	oidcMu.Lock()
	_, oldExists := oidcFlows["0"]
	n := len(oidcFlows)
	oidcMu.Unlock()
	if oldExists || n != oidcMaxFlows {
		t.Fatal("did not evict oldest within bound")
	}
	if !storeOIDCFlow("after-expiry", oidcFlow{client: "new", expires: now.Add(3 * time.Minute)}, "", now.Add(2*time.Minute)) {
		t.Fatal("expiry admission failed")
	}
	if len(oidcFlows) != 1 {
		t.Fatal("expired flows not removed")
	}
	if _, ok := takeOIDCFlow("after-expiry"); !ok {
		t.Fatal("new flow missing")
	}
	if _, ok := takeOIDCFlow("after-expiry"); ok {
		t.Fatal("flow replay allowed")
	}
}

func TestOIDCFlowSupersessionAndPerClientCap(t *testing.T) {
	resetOIDCFlowStore(t)
	now := time.Now()
	f := oidcFlow{client: "a", expires: now.Add(time.Minute)}
	for i := 0; i < oidcMaxClientFlows; i++ {
		if !storeOIDCFlow(fmt.Sprint(i), f, "", now) {
			t.Fatal("insert failed")
		}
	}
	if storeOIDCFlow("overflow", f, "unknown-cookie", now) {
		t.Fatal("client monopolized store")
	}
	if !storeOIDCFlow("replacement", f, "0", now) {
		t.Fatal("browser replacement failed")
	}
	if _, ok := oidcFlows["0"]; ok {
		t.Fatal("superseded flow remained")
	}
	if _, ok := oidcFlows["1"]; !ok {
		t.Fatal("unrelated flow lost")
	}
}

func TestOIDCAdmissionBudgetAndBound(t *testing.T) {
	resetOIDCFlowStore(t)
	now := time.Now()
	for i := 0; i < oidcStartBurst; i++ {
		if ok, _ := allowOIDCStart("a", now); !ok {
			t.Fatal("early throttle")
		}
	}
	if ok, retry := allowOIDCStart("a", now); ok || retry != 10 {
		t.Fatalf("throttle=%v retry=%d", ok, retry)
	}
	if ok, _ := allowOIDCStart("a", now.Add(oidcStartRefill)); !ok {
		t.Fatal("no refill")
	}
	for i := 1; i < oidcMaxClients; i++ {
		if ok, _ := allowOIDCStart(fmt.Sprint(i), now); !ok {
			t.Fatal("client denied")
		}
	}
	if ok, _ := allowOIDCStart("overflow", now); ok {
		t.Fatal("unbounded client bookkeeping")
	}
	if len(oidcAdmissions) != oidcMaxClients {
		t.Fatal("invalid limiter size")
	}
	if ok, _ := allowOIDCStart("overflow", now.Add(oidcFlowTTL+time.Minute)); !ok {
		t.Fatal("idle limiter slots never reclaimed")
	}
}

func TestOIDCAdmissionRejectsBeforeDiscovery(t *testing.T) {
	_, c := oidcFixture(t, nil)
	c.OIDC.Issuer = "http://127.0.0.1:1"
	for i := 0; i < oidcStartBurst; i++ {
		allowOIDCStart("192.0.2.1", time.Now())
	}
	for _, forwarded := range []string{"203.0.113.1", "203.0.113.2"} {
		r := httptest.NewRequest("GET", "/api/oidc/login", nil)
		r.Header.Set("X-Forwarded-For", forwarded)
		w := httptest.NewRecorder()
		OIDCLoginHandler(w, r)
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || w.Header().Get("Location") != "" || len(w.Result().Cookies()) != 0 {
			t.Fatalf("admission rejection=%d %v", w.Code, w.Header())
		}
	}
	if len(oidcFlows) != 0 {
		t.Fatal("throttled request allocated flow")
	}
}

func TestOIDCFlowFullStoreLoginCompletes(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	p.UserInfo = map[string]any{"preferred_username": "alice"}
	now := time.Now()
	for i := 0; i < oidcMaxFlows; i++ {
		storeOIDCFlow(fmt.Sprint(i), oidcFlow{client: fmt.Sprint(i), expires: now.Add(time.Minute)}, "", now)
	}
	_, cb := runSSO(t, p, "")
	if cb.session(t) == nil {
		t.Fatalf("full store blocked new login: %s", cb.location)
	}
}

func TestOIDCFlowConcurrentAdmissionAndConsumption(t *testing.T) {
	resetOIDCFlowStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprint(i)
			now := time.Now()
			if ok, _ := allowOIDCStart(key, now); !ok {
				t.Error("concurrent admission failed")
				return
			}
			if !storeOIDCFlow(key, oidcFlow{client: key, expires: now.Add(time.Minute)}, "", now) {
				t.Error("concurrent store failed")
				return
			}
			if _, ok := takeOIDCFlow(key); !ok {
				t.Error("concurrent consumption failed")
			}
		}(i)
	}
	wg.Wait()
	if len(oidcFlows) != 0 {
		t.Fatal("consumed flows leaked")
	}
}
