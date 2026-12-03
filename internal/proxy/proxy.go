// Package proxy provides a zero-dependency local HTTP/WebDAV and S3-subset remote
// server with deterministic fault injection (500, 429, 412 stale ETag, and mid-body
// TCP reset on PUT) backed by a confined sandbox directory.
package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Vishv07/syncfault/internal/sandbox"
)

// FaultRule configures a deterministic HTTP fault injected by the remote proxy.
type FaultRule struct {
	// Method limits injection to a specific HTTP verb ("PUT", "GET", "DELETE"), or "" for any.
	Method string
	// AfterRequests starts faulting once this many matching requests have been seen (1-indexed).
	AfterRequests int
	// Count limits how many requests are faulted. Zero faults until ClearFault is called.
	Count int
	// StatusCode returns an HTTP error (such as 500, 429, or 412) when non-zero.
	StatusCode int
	// TruncatePutBytes reads at most N bytes on a PUT and hijacks/closes the TCP socket
	// mid-body to simulate a dropped upload connection.
	TruncatePutBytes int64
}

// ObjectEntry describes a stored object returned by list requests.
type ObjectEntry struct {
	Key   string `json:"key"`
	Size  int64  `json:"size"`
	ETag  string `json:"etag"`
	MTime string `json:"mtime"`
}

// Proxy is a confined loopback HTTP/WebDAV + S3-subset server with fault injection.
type Proxy struct {
	root string
	ln   net.Listener
	srv  *http.Server

	mu            sync.Mutex
	totalRequests int
	matchedReqs   int
	faultedCount  int
	activeFault   *FaultRule
}

// Start launches the fault-injecting remote proxy backed by root on 127.0.0.1:0.
func Start(root string) (*Proxy, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create proxy root: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve proxy root: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen loopback: %w", err)
	}

	p := &Proxy{root: realRoot, ln: ln}
	p.srv = &http.Server{
		Handler:           http.HandlerFunc(p.serveHTTP),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = p.srv.Serve(ln)
	}()
	return p, nil
}

// URL returns the base http://127.0.0.1:<port> URL of the proxy.
func (p *Proxy) URL() string {
	return "http://" + p.ln.Addr().String()
}

// SetFault arms a deterministic fault rule and resets match/fault counters.
func (p *Proxy) SetFault(rule FaultRule) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := rule
	p.activeFault = &r
	p.matchedReqs = 0
	p.faultedCount = 0
}

// ClearFault disarms any active fault rule.
func (p *Proxy) ClearFault() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.activeFault = nil
}

// RequestCount returns the total number of HTTP requests handled by the proxy.
func (p *Proxy) RequestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.totalRequests
}

// Close shuts down the HTTP server and closes the listener.
func (p *Proxy) Close() error {
	if p.srv != nil {
		return p.srv.Close()
	}
	return nil
}

func (p *Proxy) shouldFault(method string) *FaultRule {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.totalRequests++

	if p.activeFault == nil {
		return nil
	}
	f := p.activeFault
	if f.Method != "" && !strings.EqualFold(f.Method, method) {
		return nil
	}
	p.matchedReqs++
	if f.AfterRequests > 0 && p.matchedReqs < f.AfterRequests {
		return nil
	}
	if f.Count > 0 && p.faultedCount >= f.Count {
		return nil
	}
	p.faultedCount++
	cp := *f
	return &cp
}

func (p *Proxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if f := p.shouldFault(r.Method); f != nil {
		if f.TruncatePutBytes > 0 && r.Method == http.MethodPut {
			_, _ = io.CopyN(io.Discard, r.Body, f.TruncatePutBytes)
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		code := f.StatusCode
		if code == 0 {
			code = http.StatusInternalServerError
		}
		if code == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "1")
		}
		http.Error(w, fmt.Sprintf("syncfault injected http %d", code), code)
		return
	}

	rel := strings.TrimPrefix(r.URL.Path, "/")
	if rel == "" && (r.Method == http.MethodGet || r.Method == "PROPFIND") {
		p.handleList(w)
		return
	}

	absPath, err := sandbox.ResolveAndConfine(p.root, rel)
	if err != nil {
		http.Error(w, "forbidden path", http.StatusForbidden)
		return
	}

	switch r.Method {
	case http.MethodPut:
		p.handlePut(w, r, absPath)
	case http.MethodGet, http.MethodHead:
		p.handleGetOrHead(w, r, absPath)
	case http.MethodDelete:
		p.handleDelete(w, absPath)
	case "MKCOL":
		if err := os.MkdirAll(absPath, 0o755); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
	case "PROPFIND":
		p.handleList(w)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (p *Proxy) handlePut(w http.ResponseWriter, r *http.Request, absPath string) {
	if ifMatch := strings.Trim(r.Header.Get("If-Match"), `"`); ifMatch != "" {
		existing, err := os.ReadFile(absPath)
		if err != nil || sha256Hex(existing) != ifMatch {
			http.Error(w, "precondition failed: ETag mismatch", http.StatusPreconditionFailed)
			return
		}
	}

	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	dir := filepath.Dir(absPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	tmpPath := filepath.Join(dir, ".tmp-proxy-"+filepath.Base(absPath))
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := os.Rename(tmpPath, absPath); err != nil {
		_ = os.Remove(tmpPath)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("ETag", `"`+sha256Hex(data)+`"`)
	w.WriteHeader(http.StatusCreated)
}

func (p *Proxy) handleGetOrHead(w http.ResponseWriter, r *http.Request, absPath string) {
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if info.IsDir() {
		p.handleList(w)
		return
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("ETag", `"`+sha256Hex(data)+`"`)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.Header().Set("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}

func (p *Proxy) handleDelete(w http.ResponseWriter, absPath string) {
	if err := os.RemoveAll(absPath); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *Proxy) handleList(w http.ResponseWriter) {
	var entries []ObjectEntry
	_ = filepath.Walk(p.root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if strings.HasPrefix(filepath.Base(path), ".tmp-proxy-") {
			return nil
		}
		rel, err := filepath.Rel(p.root, path)
		if err != nil {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		entries = append(entries, ObjectEntry{
			Key:   filepath.ToSlash(rel),
			Size:  info.Size(),
			ETag:  sha256Hex(data),
			MTime: info.ModTime().UTC().Format(time.RFC3339),
		})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	if entries == nil {
		entries = []ObjectEntry{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"objects": entries})
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
