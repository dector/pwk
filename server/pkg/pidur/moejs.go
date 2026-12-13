package pidur

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/MoeForge/moejs/node"
	"github.com/MoeForge/moejs/webapi"
)

// moeBackend uses the shared Go transport to call the trusted local guest in-process.
type moeBackend struct {
	mod           *moejs.Module
	base          *url.URL // canonical default endpoint prefix
	defaultBase   string   // original spelling used by preview and the provider SDK
	providersMu   sync.RWMutex
	providers     map[string]struct{}
	model, apiKey string
}

type moeProcess struct {
	loop               *eventloop.Loop
	dispatch, shutdown moejs.Value
	direct             map[string]moejs.Value
	ctx                context.Context
	cancel             context.CancelFunc
	dataDir            string
	databases          map[string]moeDatabase // event loop owns the connections until stopped
	stopped            chan struct{}
}

const moeBoot = `
if (typeof FinalizationRegistry === "undefined") {
  // The text-chat guest does not need the regexp cache's finalizers.
  globalThis.FinalizationRegistry = class { register() {} };
}
if (typeof FormData === "undefined") {
  globalThis.FormData = class { constructor() { throw new Error("multipart is not supported"); } };
}
const log = (...args) => hostLog(args.map(String).join(" "));
globalThis.console = { warn: log, error: log, log, info: log, debug: () => {} };
globalThis.crypto = {
  getRandomValues(bytes) {
    if (!(bytes instanceof Uint8Array)) throw new TypeError("expected Uint8Array");
    const hex = hostRandomHex(bytes.length);
    for (let i = 0; i < bytes.length; i++) bytes[i] = parseInt(hex.slice(i*2, i*2+2), 16);
    return bytes;
  },
  randomUUID() {
    const hex = hostRandomHex(16);
    // Set the version nibble to 4 and the RFC 4122 variant bits to 10.
    const variant = (parseInt(hex[16], 16) & 0x3) | 0x8;
    return hex.slice(0, 8) + "-" + hex.slice(8, 12) + "-4" + hex.slice(13, 16)
      + "-" + variant.toString(16) + hex.slice(17, 20) + "-" + hex.slice(20);
  }
};
`

// NewMoeWorker loads a browser-target PWK guest bundle. The data directory can
// reuse Bun storage after the old server has been stopped.
func NewMoeWorker(ctx context.Context, bundlePath, dataDir string) (*Worker, error) {
	if bundlePath == "" {
		return nil, errors.New("PWK_MOEJS_BUNDLE is required when PWK_ENGINE=moejs (see ror server:2)")
	}
	source, err := os.ReadFile(bundlePath)
	if err != nil {
		return nil, fmt.Errorf("read moejs bundle (run ror server:2): %w", err)
	}
	return NewEmbeddedMoeWorker(ctx, string(source), dataDir)
}

// NewEmbeddedMoeWorker loads a browser-target PWK guest bundle from memory.
func NewEmbeddedMoeWorker(ctx context.Context, source, dataDir string) (*Worker, error) {
	if strings.TrimSpace(source) == "" {
		return nil, errors.New("moejs bundle is empty")
	}
	if dataDir == "" {
		dataDir = ".pwk/moejs/engine"
	}
	baseURL := strings.TrimSpace(os.Getenv("PWK_PROVIDER_BASE_URL"))
	if baseURL == "" {
		baseURL = "http://127.0.0.1:23162/v1"
	}
	base, err := parseMoeBase(baseURL)
	if err != nil {
		return nil, err
	}
	entry, err := moejs.Compile("pwk-moejs.js", source)
	if err != nil {
		return nil, fmt.Errorf("compile moejs bundle: %w", err)
	}
	// The protocol only needs POSIX absolute-path detection (the server is POSIX).
	path, err := moejs.Compile("node:path", `export const isAbsolute = path => path.startsWith("/");`)
	if err != nil {
		return nil, err
	}
	mod, err := moejs.Link(entry, func(_ moejs.Referrer, specifier string) (*moejs.Module, error) {
		if specifier == "node:path" {
			return path, nil
		}
		return nil, fmt.Errorf("unsupported import %q", specifier)
	})
	if err != nil {
		return nil, err
	}
	w, err := newWorker(ctx, "", dataDir, nil, "")
	if err != nil {
		return nil, err
	}
	w.moe = &moeBackend{mod: mod, base: base, defaultBase: strings.TrimRight(baseURL, "/"), model: os.Getenv("PWK_MODEL"), apiKey: os.Getenv("PWK_PROVIDER_API_KEY")}
	return w, nil
}

var errMoeBaseURL = errors.New("provider base URL must be an HTTP(S) URL without credentials, query, fragment, or unsupported path escapes")

func parseMoeBase(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || u.User != nil || strings.ContainsAny(raw, "#\\") || u.ForceQuery || u.RawQuery != "" {
		return nil, errMoeBaseURL
	}
	if u.Host, err = moeProviderHost(u); err != nil {
		return nil, err
	}
	// Fetch removes dot segments after the SDK appends an endpoint. Clean
	// the prefix as if another segment follows; do not collapse empty
	// segments as path.Clean would ("/v1//./models" is "/v1//models").
	var segments []string
	if path := u.EscapedPath(); path != "" {
		for segment := range strings.SplitSeq(path[1:], "/") {
			// Fetch recognizes encoded dots only in whole dot segments.
			switch strings.ReplaceAll(strings.ReplaceAll(segment, "%2e", "."), "%2E", ".") {
			case ".":
			case "..":
				if len(segments) > 0 {
					segments = segments[:len(segments)-1]
				}
			default:
				if strings.Contains(segment, "%") {
					return nil, errMoeBaseURL
				}
				segments = append(segments, segment)
			}
		}
	}
	u.Path, u.RawPath = "", ""
	if len(segments) > 0 {
		u.Path = "/" + strings.Join(segments, "/")
	}
	if u.EscapedPath() != u.Path {
		return nil, errMoeBaseURL
	}
	return u, nil
}

func moeProviderHost(u *url.URL) (string, error) {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" {
		return "", errMoeBaseURL
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return "", errMoeBaseURL
		}
		host = "[" + ip.String() + "]"
	} else if host == "" || strings.ContainsFunc(host, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_')
	}) {
		return "", errMoeBaseURL
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return "", errMoeBaseURL
		}
		if !(u.Scheme == "http" && n == 80 || u.Scheme == "https" && n == 443) {
			host += ":" + strconv.FormatUint(n, 10)
		}
	}
	return host, nil
}

// Only the Go command writer can extend this set; the guest has lookup only.
func (b *moeBackend) registerProviders(bases []string) {
	if len(bases) == 0 {
		return
	}
	b.providersMu.Lock()
	defer b.providersMu.Unlock()
	if b.providers == nil {
		b.providers = make(map[string]struct{})
	}
	for _, base := range bases {
		b.providers[base] = struct{}{}
	}
}

func (b *moeBackend) hasProvider(base string) bool {
	if base == b.base.String() {
		return true
	}
	b.providersMu.RLock()
	defer b.providersMu.RUnlock()
	_, ok := b.providers[base]
	return ok
}

func (b *moeBackend) allow(req *http.Request) error {
	u := req.URL
	// Fetch already normalized the path; compare it verbatim. In
	// particular, never canonicalize an escaped path into an allowed one.
	if u.User == nil && u.RawPath == "" && !u.ForceQuery && u.RawQuery == "" && u.Fragment == "" &&
		(req.Host == "" || req.Host == u.Host) {
		if host, err := moeProviderHost(u); err == nil {
			origin := u.Scheme + "://" + host
			for _, endpoint := range [...]struct{ method, suffix string }{
				{"GET", "/models"}, {"POST", "/chat/completions"}, {"POST", "/responses"},
			} {
				if prefix, ok := strings.CutSuffix(u.Path, endpoint.suffix); ok && req.Method == endpoint.method && b.hasProvider(origin+prefix) {
					return nil
				}
			}
		}
	}
	return errors.New("only configured provider API endpoints are allowed")
}

func (w *Worker) startMoeLocked() (*process, error) {
	b := w.moe
	rt := moejs.NewRuntime(moejs.Options{MemoryLimit: 256 << 20})
	ctx, cancel := context.WithCancel(w.ctx)
	m := &moeProcess{ctx: ctx, cancel: cancel, dataDir: w.dataDir, databases: make(map[string]moeDatabase), stopped: make(chan struct{})}
	fatal := func() { m.loop.Interrupt("embedded engine failure") }
	loop, err := eventloop.New(rt, eventloop.Options{OnError: func(error) { fatal() }})
	if err != nil {
		cancel()
		return nil, err
	}
	m.loop = loop
	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("provider redirects are disabled") }}
	web, err := webapi.Install(loop, webapi.Options{Client: client, Allow: b.allow, Context: ctx})
	if err != nil {
		cancel()
		return nil, err
	}
	cleanupWeb := func() { web.Close(); client.CloseIdleConnections() }
	buffer, err := node.InstallLoop(loop, node.Options{Buffer: true})
	if err != nil {
		cancel()
		cleanupWeb()
		return nil, err
	}
	fs := newMoeToolFS()
	shell := newMoeShellRunner(ctx)
	// Only the guest thread touches this map until the loop has stopped.
	const maxShellJobs = 32
	const maxShellOptions = 64 << 10
	jobs := make(map[string]*moeShellJob)
	var nextJob uint64
	cleanup := func() {
		cancel()
		cleanupWeb()
		loop.Terminate()
		fs.close()
		shell.Close()
		for id, job := range jobs {
			// Close joined the producer, so draining cannot wait. Remove only
			// unreported spills; paths already returned to the guest stay valid.
			for {
				if _, result := job.Poll(); result != nil {
					if result.SpillPath != "" {
						_ = os.Remove(result.SpillPath)
					}
					break
				}
			}
			delete(jobs, id)
		}
		buffer.Close()
		for _, db := range m.databases {
			_ = db.close()
		}
	}
	p := newProcess()
	p.moe = m
	globals := map[string]any{
		"process": map[string]any{"env": map[string]string{"PWK_MODEL": b.model, "PWK_PROVIDER_BASE_URL": b.defaultBase, "PWK_PROVIDER_API_KEY": b.apiKey}},
		"hostLog": moeStrings(1, func(a []string) (moejs.Value, error) {
			// The guest uses this for fixed Durable categories. Don't relay SDK logs.
			if strings.HasPrefix(a[0], "Durable report: ") {
				slog.Warn(a[0])
			}
			return moejs.Undefined(), nil
		}),
		"hostAllowedBaseURL": moeStrings(1, func(a []string) (moejs.Value, error) {
			u, err := parseMoeBase(a[0])
			return rt.FromGo(err == nil && b.hasProvider(u.String()))
		}),
		"hostEmit": moeStrings(1, func(a []string) (moejs.Value, error) {
			var r reply
			if len(a[0]) > 8<<20 || json.Unmarshal([]byte(a[0]), &r) != nil {
				fatal()
				return moejs.Undefined(), errors.New("invalid engine frame")
			}
			w.receive(p, r)
			return moejs.Undefined(), nil
		}),
		"hostFatal":  moeStrings(1, func(_ []string) (moejs.Value, error) { fatal(); return moejs.Undefined(), nil }),
		"hostClosed": moeStrings(0, func(_ []string) (moejs.Value, error) { loop.StopNoWait(); return moejs.Undefined(), nil }),
		"hostRandomHex": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if len(args) != 1 {
				return moejs.Undefined(), errors.New("expected byte count")
			}
			n, ok := args[0].IsInt32()
			if !ok || n < 0 || n > 65536 {
				return moejs.Undefined(), errors.New("invalid byte count")
			}
			data := make([]byte, n)
			if _, err := rand.Read(data); err != nil {
				return moejs.Undefined(), err
			}
			return moejs.String(hex.EncodeToString(data)), nil
		}),
		"hostToolFS": fs.native(ctx, loop),
		"hostShellStart": moeStrings(3, func(a []string) (moejs.Value, error) {
			if len(jobs) >= maxShellJobs {
				return moejs.String(`{"code":"busy","message":"Too many outstanding shell jobs"}`), nil
			}
			var options *moeShellOptions
			if len(a[2]) > maxShellOptions || json.Unmarshal([]byte(a[2]), &options) != nil || options == nil {
				return moejs.String(`{"code":"invalid","message":"Invalid shell options"}`), nil
			}
			// Start only schedules work. Process and filesystem I/O run off-loop.
			job, err := shell.Start(a[1], a[0], *options)
			if err != nil {
				return moejs.String(`{"code":"aborted","message":"aborted"}`), nil
			}
			nextJob++
			id := strconv.FormatUint(nextJob, 10)
			jobs[id] = job
			return moejs.String(`{"id":"` + id + `"}`), nil
		}),
		"hostShellPoll": moeStrings(1, func(a []string) (moejs.Value, error) {
			job := jobs[a[0]]
			if job == nil {
				return moejs.String(`{"chunks":[],"result":{"exitCode":0,"code":"aborted","message":"Unknown shell job"}}`), nil
			}
			chunks, result := job.Poll()
			if result != nil {
				delete(jobs, a[0])
				// OS errors can include local paths or environment details.
				switch result.Code {
				case "spawn_error":
					result.Message = "Could not start shell command"
				case "unknown":
					result.Message = "Local shell operation failed"
				}
			}
			if chunks == nil {
				chunks = []moeShellChunk{}
			}
			data, _ := json.Marshal(struct {
				Chunks []moeShellChunk `json:"chunks"`
				Result *moeShellResult `json:"result,omitempty"`
			}{chunks, result})
			return moejs.String(string(data)), nil
		}),
		"hostShellCancel": moeStrings(1, func(a []string) (moejs.Value, error) {
			if job := jobs[a[0]]; job != nil {
				job.Cancel()
			}
			return moejs.Undefined(), nil
		}),
		"hostSQL": moeStrings(4, func(a []string) (moejs.Value, error) {
			value, err := m.sql(a[0], a[1], a[2], a[3])
			if err == nil {
				var data []byte
				data, err = json.Marshal(map[string]any{"value": value})
				if err == nil {
					return moejs.String(string(data)), nil
				}
			}
			data, _ := json.Marshal(map[string]string{"error": err.Error()})
			return moejs.String(string(data)), nil
		}),
	}
	init := func() error {
		for k, v := range globals {
			if err := rt.SetGlobal(k, v); err != nil {
				return err
			}
		}
		boot, err := moejs.CompileScript("moe-host.js", moeBoot)
		if err != nil {
			return err
		}
		if _, err := rt.RunScript(boot); err != nil {
			return err
		}
		if err := rt.Load(b.mod); err != nil {
			return err
		}
		var ok bool
		if m.dispatch, ok = rt.Export("dispatch"); !ok {
			return errors.New("moejs bundle has no dispatch export")
		}
		if m.shutdown, ok = rt.Export("shutdown"); !ok {
			return errors.New("moejs bundle has no shutdown export")
		}
		m.direct = make(map[string]moejs.Value, 3)
		for _, name := range []string{"preview", "submit", "interrupt"} {
			fn, ok := rt.Export(name)
			if !ok || !fn.IsObject() || !fn.AsObject().IsCallable() {
				return fmt.Errorf("moejs bundle has no callable %s export", name)
			}
			m.direct[name] = fn
		}
		return nil
	}
	if err := init(); err != nil {
		cleanup()
		return nil, fmt.Errorf("start moejs guest: %w", err)
	}
	w.process = p
	go w.writeLoop(p)
	go func() {
		// Keep the loop alive for commands even with no JS timer or fetch pending.
		err := loop.Run(func(*moejs.Runtime) error { _ = loop.Hold(); return nil })
		if err != nil {
			slog.Warn("embedded engine stopped", "error", err)
		}
		w.fail(p, errors.New("embedded engine stopped"))
		cleanup()
		w.mu.Lock()
		if w.process == p {
			w.process = nil
		}
		close(m.stopped)
		w.mu.Unlock()
	}()
	return p, nil
}

func moeStrings(n int, fn func([]string) (moejs.Value, error)) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if len(args) != n {
			return moejs.Undefined(), errors.New("invalid host argument count")
		}
		a := make([]string, n)
		for i, v := range args {
			if !v.IsString() {
				return moejs.Undefined(), errors.New("expected host string argument")
			}
			a[i] = v.String()
		}
		return fn(a)
	}
}

func (m *moeProcess) stopNow() { m.cancel(); m.loop.Interrupt("embedded engine stopped") }

func (w *Worker) sendMoe(p *process, frame commandFrame) error {
	m := p.moe
	executed := make(chan error, 1)
	if !m.loop.RunOnLoop(func(rt *moejs.Runtime) {
		fn, direct := m.direct[frame.method]
		if !direct {
			_, err := rt.CallFunction(m.dispatch, moejs.Undefined(), moejs.String(string(frame.data)))
			executed <- err
			return
		}
		raw, err := rt.ParseJSON(frame.data)
		if err == nil {
			_, err = rt.CallFunction(fn, moejs.Undefined(), raw, w.moeCompletion(rt, p, frame.id))
		}
		executed <- err
	}) {
		return errors.New("embedded loop is closed")
	}
	// Wait only for the export to return, not for the command to complete.
	select {
	case err := <-executed:
		return err
	case <-p.done:
		return errors.New("embedded loop is closed")
	}
}

func (w *Worker) moeCompletion(rt *moejs.Runtime, p *process, id string) moejs.Value {
	completed := false // the callback only runs on the event loop
	return rt.Function("complete", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		invalid := func() (moejs.Value, error) {
			err := errors.New("invalid embedded command completion")
			w.fail(p, err)
			return moejs.Undefined(), err
		}
		if completed || len(args) != 1 || !args[0].IsObject() {
			return invalid()
		}
		completed = true
		var r reply
		ok, err := rt.Get(args[0], "ok")
		if err != nil || !ok.IsBool() || rt.UnmarshalWith(args[0], &r, moejs.DecodeOptions{MaxBytes: 8 << 20}) != nil {
			return invalid()
		}
		r.ID, r.Event = id, "" // completions can only deliver to their Go-owned call
		w.receive(p, r)
		return moejs.Undefined(), nil
	})
}

func (m *moeProcess) closeGuest() {
	if !m.loop.RunOnLoop(func(rt *moejs.Runtime) {
		if _, err := rt.CallFunction(m.shutdown, moejs.Undefined()); err != nil {
			m.stopNow()
		}
	}) {
		m.stopNow()
	}
}
