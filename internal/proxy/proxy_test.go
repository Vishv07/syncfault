package proxy

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestProxyCRUDAndETagPrecondition(t *testing.T) {
	p, err := Start(t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close()

	// PUT object
	req, _ := http.NewRequest(http.MethodPut, p.URL()+"/docs/hello.txt", strings.NewReader("v1-bytes"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT: %v", err)
	}
	etag := resp.Header.Get("ETag")
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || etag == "" {
		t.Fatalf("expected 201 with ETag, got %d etag=%q", resp.StatusCode, etag)
	}

	// GET object
	getResp, err := http.Get(p.URL() + "/docs/hello.txt")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(getResp.Body)
	getResp.Body.Close()
	if getResp.StatusCode != http.StatusOK || string(body) != "v1-bytes" {
		t.Fatalf("unexpected GET: %d %q", getResp.StatusCode, string(body))
	}

	// Conditional PUT with stale If-Match must return 412
	staleReq, _ := http.NewRequest(http.MethodPut, p.URL()+"/docs/hello.txt", strings.NewReader("v2"))
	staleReq.Header.Set("If-Match", `"deadbeef"`)
	staleResp, err := http.DefaultClient.Do(staleReq)
	if err != nil {
		t.Fatalf("stale PUT: %v", err)
	}
	staleResp.Body.Close()
	if staleResp.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("expected 412 Precondition Failed, got %d", staleResp.StatusCode)
	}

	// List root
	listResp, err := http.Get(p.URL() + "/")
	if err != nil {
		t.Fatalf("LIST: %v", err)
	}
	var listed struct {
		Objects []ObjectEntry `json:"objects"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&listed)
	listResp.Body.Close()
	if len(listed.Objects) != 1 || listed.Objects[0].Key != "docs/hello.txt" {
		t.Fatalf("unexpected object list: %+v", listed.Objects)
	}

	// DELETE object
	delReq, _ := http.NewRequest(http.MethodDelete, p.URL()+"/docs/hello.txt", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE: %v", err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 No Content, got %d", delResp.StatusCode)
	}
}

func TestProxyFaultInjectionStatusAndTCPReset(t *testing.T) {
	p, err := Start(t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close()

	// 1. Inject 429 Too Many Requests on the 2nd PUT for 1 request
	p.SetFault(FaultRule{
		Method:        http.MethodPut,
		AfterRequests: 2,
		Count:         1,
		StatusCode:    http.StatusTooManyRequests,
	})

	doPut := func(path, data string) (*http.Response, error) {
		req, _ := http.NewRequest(http.MethodPut, p.URL()+path, strings.NewReader(data))
		return http.DefaultClient.Do(req)
	}

	r1, err := doPut("/a.txt", "one")
	if err != nil || r1.StatusCode != http.StatusCreated {
		t.Fatalf("1st PUT should succeed, got %v err=%v", r1, err)
	}
	r1.Body.Close()

	r2, err := doPut("/b.txt", "two")
	if err != nil || r2.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("2nd PUT should return 429, got %v err=%v", r2, err)
	}
	r2.Body.Close()

	r3, err := doPut("/b.txt", "two")
	if err != nil || r3.StatusCode != http.StatusCreated {
		t.Fatalf("3rd PUT after Count=1 should succeed, got %v err=%v", r3, err)
	}
	r3.Body.Close()

	// 2. Inject mid-body TCP reset on PUT
	p.SetFault(FaultRule{
		Method:           http.MethodPut,
		AfterRequests:    1,
		Count:            1,
		TruncatePutBytes: 16,
	})
	payload := bytes.Repeat([]byte("A"), 4096)
	req, _ := http.NewRequest(http.MethodPut, p.URL()+"/torn.bin", bytes.NewReader(payload))
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("expected TCP reset error during truncated PUT, got status %d", resp.StatusCode)
	}

	// Verify torn.bin was never committed on disk
	check, err := http.Get(p.URL() + "/torn.bin")
	if err != nil {
		t.Fatalf("GET after reset: %v", err)
	}
	check.Body.Close()
	if check.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for aborted PUT, got %d", check.StatusCode)
	}
}
