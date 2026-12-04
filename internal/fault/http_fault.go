package fault

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/Vishv07/syncfault/internal/proxy"
	"github.com/Vishv07/syncfault/internal/sandbox"
)

func init() {
	Register("http_fault", func(params map[string]string, seed uint64) Injector {
		return NewHTTPFaultInjector(params, seed)
	})
}

// HTTPFaultInjector launches the loopback WebDAV/S3-subset proxy against sb.Remote,
// publishes its URL on sb.RemoteURL, and arms a deterministic HTTP fault (500, 429,
// 412, or mid-body TCP reset) when Fire() triggers.
type HTTPFaultInjector struct {
	BaseTapInjector
	Params map[string]string
	Seed   uint64
	Proxy  *proxy.Proxy
}

// NewHTTPFaultInjector constructs an HTTP remote fault injector.
func NewHTTPFaultInjector(params map[string]string, seed uint64) *HTTPFaultInjector {
	h := &HTTPFaultInjector{Params: params, Seed: seed}
	h.FaultName = "http_fault"
	h.doFire = func() error {
		if h.Proxy != nil {
			h.Proxy.SetFault(parseHTTPFaultRule(h.Params))
		}
		if h.Sandbox != nil {
			marker := filepath.Join(h.Sandbox.Work, "fault-http.active")
			_ = os.WriteFile(marker, []byte(fmt.Sprintf("url=%s\n", h.Sandbox.RemoteURL)), 0o644)
		}
		return nil
	}
	h.doHeal = func() error {
		if h.Proxy != nil {
			h.Proxy.ClearFault()
		}
		if h.Sandbox != nil {
			_ = os.Remove(filepath.Join(h.Sandbox.Work, "fault-http.active"))
		}
		return nil
	}
	return h
}

// Arm starts the local HTTP proxy backed by sb.Remote, registers cleanup on sandbox
// teardown, and wires the standard OpIndex journal tap.
func (h *HTTPFaultInjector) Arm(ctx context.Context, trigger Trigger, sb *sandbox.Sandbox) error {
	if sb != nil && h.Proxy == nil {
		p, err := proxy.Start(sb.Remote)
		if err != nil {
			return fmt.Errorf("start http_fault proxy: %w", err)
		}
		h.Proxy = p
		sb.RemoteURL = p.URL()
		sb.RegisterCleanup(func() { _ = p.Close() })
	}
	return h.BaseTapInjector.Arm(ctx, trigger, sb)
}

func parseHTTPFaultRule(params map[string]string) proxy.FaultRule {
	rule := proxy.FaultRule{
		Method:     params["method"],
		StatusCode: 500,
	}
	if v, err := strconv.Atoi(params["status"]); err == nil && v > 0 {
		rule.StatusCode = v
	}
	if v, err := strconv.Atoi(params["after"]); err == nil && v > 0 {
		rule.AfterRequests = v
	}
	if v, err := strconv.Atoi(params["count"]); err == nil && v > 0 {
		rule.Count = v
	}
	if v, err := strconv.ParseInt(params["truncate_bytes"], 10, 64); err == nil && v > 0 {
		rule.TruncatePutBytes = v
	}
	return rule
}
