package fault

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Vishv07/syncfault/internal/sandbox"
)

func TestHTTPFaultInjectorArmsProxyFiresAndHeals(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	sb, err := sandbox.New("http-fault-test", false)
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Teardown()

	inj, err := New("http_fault", map[string]string{
		"method": "PUT",
		"status": "429",
		"count":  "1",
	}, 7)
	if err != nil {
		t.Fatalf("fault.New(http_fault): %v", err)
	}
	if err := inj.Arm(context.Background(), Trigger{OpIndex: 1}, sb); err != nil {
		t.Fatalf("Arm: %v", err)
	}
	if sb.RemoteURL == "" {
		t.Fatal("expected Arm to populate sb.RemoteURL")
	}

	// Before Fire(), PUT should succeed
	req1, _ := http.NewRequest(http.MethodPut, sb.RemoteURL+"/a.txt", strings.NewReader("ok"))
	r1, err := http.DefaultClient.Do(req1)
	if err != nil || r1.StatusCode != http.StatusCreated {
		t.Fatalf("pre-fault PUT failed: %v err=%v", r1, err)
	}
	r1.Body.Close()

	// Fire() arms HTTP 429
	if err := inj.Fire(); err != nil {
		t.Fatalf("Fire: %v", err)
	}
	req2, _ := http.NewRequest(http.MethodPut, sb.RemoteURL+"/b.txt", strings.NewReader("rate-limited"))
	r2, err := http.DefaultClient.Do(req2)
	if err != nil || r2.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after Fire(), got %v err=%v", r2, err)
	}
	r2.Body.Close()

	// Heal() clears fault while keeping proxy reachable for recovery
	if err := inj.Heal(); err != nil {
		t.Fatalf("Heal: %v", err)
	}
	req3, _ := http.NewRequest(http.MethodPut, sb.RemoteURL+"/b.txt", strings.NewReader("recovered"))
	r3, err := http.DefaultClient.Do(req3)
	if err != nil || r3.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 after Heal(), got %v err=%v", r3, err)
	}
	r3.Body.Close()
}
