package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	moeShellQueueSize  = 8
	moeShellReadSize   = 16 * 1024
	moeShellExitGrace  = 100 * time.Millisecond
	moeShellMaxTimeout = 2147483.647 // seconds; Node's maximum timer delay
)

var errMoeShellTimeout = errors.New("shell command timed out")

type Options struct {
	Cwd        string            `json:"cwd,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	InheritEnv *bool             `json:"inheritEnv,omitempty"` // nil means true
	Timeout    *float64          `json:"timeout,omitempty"`    // seconds; nil means no timeout
	Spill      *moeShellSpill    `json:"spill,omitempty"`
	Minimize   bool              `json:"minimize,omitempty"`
}

type moeShellSpill struct {
	AfterBytes int64 `json:"afterBytes"`
	AfterLines int64 `json:"afterLines"`
}

type Chunk struct {
	Stream string `json:"stream"` // stdout or stderr
	Text   string `json:"text"`
}

type Result struct {
	ExitCode  int    `json:"exitCode"` // meaningful only if Code is empty (including nonzero exits)
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
	SpillPath string `json:"spillPath,omitempty"`
}

// One runner per engine. No worker goroutine ever calls into the JS runtime.
type Runner struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	jobs   sync.WaitGroup
}

func NewRunner(parent context.Context) *Runner {
	ctx, cancel := context.WithCancel(parent)
	return &Runner{ctx: ctx, cancel: cancel}
}

// Start schedules a Bash string without doing process or filesystem I/O. The
// bridge owns the job handle. Options must not be mutated after this call.
func (r *Runner) Start(command, baseDir string, options Options) (*Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	job := &Job{cancel: cancel, output: make(chan Chunk, moeShellQueueSize)}
	r.jobs.Go(func() {
		defer cancel()
		job.result = job.run(ctx, command, baseDir, options)
		close(job.output)
	})
	return job, nil
}

// Close cancels and joins all jobs, even if nobody is polling. Call from engine
// teardown, not a JS native callback. Reported spill files outlive the runner.
func (r *Runner) Close() {
	r.mu.Lock()
	r.cancel()
	r.mu.Unlock()
	r.jobs.Wait()
}

type Job struct {
	cancel context.CancelFunc
	output chan Chunk
	result Result // published by closing output
}

// Poll never waits. Deliver the chunks before the result, which is nil until
// completion. Poll from a single consumer and release the handle at completion.
func (j *Job) Poll() (chunks []Chunk, result *Result) {
	for len(chunks) < moeShellQueueSize {
		select {
		case chunk, ok := <-j.output:
			if !ok {
				result := j.result
				return chunks, &result
			}
			chunks = append(chunks, chunk)
		default:
			return chunks, nil
		}
	}
	return chunks, nil
}

// Cancel is nonblocking and idempotent. Poll for the terminal result if the
// request is still of interest. Cancellation can omit output not yet queued.
func (j *Job) Cancel() { j.cancel() }

func moeShellFailure(code, message string) Result {
	return Result{Code: code, Message: message}
}

func (j *Job) run(ctx context.Context, command, baseDir string, options Options) Result {
	if ctx.Err() != nil {
		return moeShellFailure("aborted", "aborted")
	}
	var timeout time.Duration
	if options.Timeout != nil {
		t := *options.Timeout
		switch {
		case math.IsNaN(t), math.IsInf(t, 0), t <= 0:
			return moeShellFailure("timeout", "Invalid timeout: must be a finite number of seconds")
		case t > moeShellMaxTimeout:
			return moeShellFailure("timeout", "Invalid timeout: maximum is 2147483.647 seconds")
		}
		// Node timers use integer milliseconds, with 1ms as the minimum.
		timeout = max(1, time.Duration(t*1000)) * time.Millisecond
	}
	cwd, err := moeShellCwd(baseDir, options.Cwd)
	if err != nil {
		return moeShellFailure("spawn_error", err.Error())
	}
	env, err := moeShellEnv(options)
	if err != nil {
		return moeShellFailure("spawn_error", err.Error())
	}
	cmd := exec.Command(moeShellProgram(), "-c", command)
	cmd.Dir, cmd.Env = cwd, env
	if err := moeShellPrepareProcess(cmd); err != nil {
		return moeShellFailure("shell_unavailable", err.Error())
	}
	stdout, stdoutWriter, err := os.Pipe()
	if err != nil {
		return moeShellFailure("spawn_error", err.Error())
	}
	defer stdout.Close()
	defer stdoutWriter.Close()
	stderr, stderrWriter, err := os.Pipe()
	if err != nil {
		return moeShellFailure("spawn_error", err.Error())
	}
	defer stderr.Close()
	defer stderrWriter.Close()
	cmd.Stdout, cmd.Stderr = stdoutWriter, stderrWriter // nil Stdin maps to /dev/null
	if ctx.Err() != nil {
		return moeShellFailure("aborted", "aborted")
	}
	if err := cmd.Start(); err != nil {
		return moeShellFailure("spawn_error", err.Error())
	}
	stdoutWriter.Close()
	stderrWriter.Close()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, timeout, errMoeShellTimeout)
		defer cancel()
	}
	return j.collect(ctx, cmd, stdout, stderr, command, options)
}

type moeShellRead struct {
	stream int
	data   []byte
	err    error
}

func moeShellReadPipe(ctx context.Context, pipe *os.File, stream int, reads chan<- moeShellRead) {
	var buf [moeShellReadSize]byte
	for {
		n, err := pipe.Read(buf[:])
		if n != 0 {
			select {
			case reads <- moeShellRead{stream: stream, data: bytes.Clone(buf[:n])}:
			case <-ctx.Done():
				return
			}
		}
		if err != nil {
			select {
			case reads <- moeShellRead{stream: stream, err: err}:
			case <-ctx.Done():
			}
			return
		}
	}
}

func (j *Job) collect(ctx context.Context, cmd *exec.Cmd, stdout, stderr *os.File, command string, options Options) Result {
	readCtx, stopReading := context.WithCancel(ctx)
	reads := make(chan moeShellRead)
	var readers sync.WaitGroup
	readers.Go(func() { moeShellReadPipe(readCtx, stdout, 0, reads) })
	readers.Go(func() { moeShellReadPipe(readCtx, stderr, 1, reads) })
	defer func() {
		stopReading()
		stdout.Close()
		stderr.Close()
		readers.Wait()
	}()

	exit := make(chan error, 1)
	go func() { exit <- cmd.Wait() }()
	var waitErr, outputErr error
	var idle *time.Timer
	var idleC <-chan time.Time
	armIdle := func() {
		if idle == nil {
			idle = time.NewTimer(moeShellExitGrace)
			idleC = idle.C
		} else {
			idle.Reset(moeShellExitGrace)
		}
	}
	defer func() {
		if idle != nil {
			idle.Stop()
		}
	}()

	spill := moeShellSpillFile{limits: options.Spill}
	minimizer := newMoeShellMinimizer(command, options)
	emit := func(stream, text string) {
		if minimizer.buffer(stream, text, spill.path != "") {
			return
		}
		minimizer.flush(ctx, j)
		j.emit(ctx, stream, text)
	}
	var decoder [2]moeShellDecoder
	streams := [...]string{"stdout", "stderr"}
	for open := len(streams); (exit != nil || open != 0) && ctx.Err() == nil && outputErr == nil; {
		select {
		case <-ctx.Done():
		case waitErr = <-exit:
			exit = nil
			if open != 0 {
				armIdle()
			}
		case <-idleC:
			// A background process can keep stdio open after Bash exits.
			open = 0
		case read := <-reads:
			if read.err != nil {
				if errors.Is(read.err, io.EOF) {
					open--
				} else {
					outputErr = read.err
				}
				continue
			}
			outputErr = spill.write(read.data)
			if outputErr == nil {
				emit(streams[read.stream], decoder[read.stream].decode(read.data, false))
			}
			if exit == nil {
				// Time blocked by the consumer is not idle time for stdio.
				armIdle()
			}
		}
	}
	if err := spill.close(); outputErr == nil {
		outputErr = err
	}
	if outputErr == nil {
		for i, stream := range streams {
			emit(stream, decoder[i].decode(nil, true))
		}
	}
	if ctx.Err() != nil || outputErr != nil {
		moeShellKillProcess(cmd)
	}
	if exit != nil {
		waitErr = <-exit
	}

	var result Result
	switch {
	case context.Cause(ctx) == errMoeShellTimeout:
		result = moeShellFailure("timeout", "timeout:"+strconv.FormatFloat(*options.Timeout, 'f', -1, 64))
	case ctx.Err() != nil:
		result = moeShellFailure("aborted", "aborted")
	case outputErr != nil:
		result = moeShellFailure("unknown", outputErr.Error())
	case waitErr != nil:
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			result.ExitCode = moeShellExitCode(exitErr.ProcessState)
		} else {
			result = moeShellFailure("unknown", waitErr.Error())
		}
	}
	minimizer.finish(ctx, j, &spill, result)
	result.SpillPath = spill.path
	return result
}

func (j *Job) emit(ctx context.Context, stream, text string) {
	if text == "" {
		return
	}
	chunk := Chunk{Stream: stream, Text: text}
	select {
	case j.output <- chunk:
		return
	default:
	}
	select {
	case j.output <- chunk:
	case <-ctx.Done():
	}
}

func moeShellProgram() string {
	if _, err := os.Stat("/bin/bash"); err == nil {
		return "/bin/bash"
	}
	if path, err := exec.LookPath("bash"); err == nil {
		return path
	}
	return "sh"
}

func moeShellCwd(base, override string) (string, error) {
	if override == "" {
		return base, nil
	}
	if override == "~" || strings.HasPrefix(override, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			override = filepath.Join(home, strings.TrimPrefix(override[1:], "/"))
		}
	} else if strings.HasPrefix(override, "file://") {
		if u, err := url.Parse(override); err == nil && (u.Host == "" || strings.EqualFold(u.Host, "localhost")) &&
			!strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") && filepath.IsAbs(u.Path) {
			override = u.Path
		}
	}
	if !filepath.IsAbs(override) {
		override = filepath.Join(base, override)
	}
	return filepath.Abs(override)
}

func moeShellEnv(options Options) ([]string, error) {
	// Local dev commands get their normal environment, not PWK's provider
	// settings. This is not a sandbox or protection against reading local files.
	allowed := func(key string) bool {
		key = strings.ToUpper(key)
		if strings.HasPrefix(key, "PWK_PROVIDER_") {
			return false
		}
		switch key {
		case "PWK_MOEJS_ENV_FILE", "OPENAI_API_KEY", "OPENAI_ACCESS_TOKEN", "AZURE_OPENAI_API_KEY",
			"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "GEMINI_API_KEY", "GOOGLE_API_KEY", "OPENROUTER_API_KEY":
			return false
		}
		return true
	}
	env := make([]string, 0) // must be non-nil even with inheritEnv:false
	if options.InheritEnv == nil || *options.InheritEnv {
		for _, entry := range os.Environ() {
			key, _, _ := strings.Cut(entry, "=")
			if allowed(key) {
				env = append(env, entry)
			}
		}
	}
	for key, value := range options.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") {
			return nil, errors.New("invalid shell environment variable name")
		}
		if allowed(key) {
			// os/exec uses the last occurrence, so explicit values win.
			env = append(env, key+"="+value)
		}
	}
	return env, nil
}

// Independent streaming UTF-8 decoders for stdout and stderr. Match
// TextDecoder's replacement of maximal invalid prefixes and leading BOM strip.
type moeShellDecoder struct {
	pending []byte
	started bool
}

func (d *moeShellDecoder) decode(data []byte, eof bool) string {
	if len(d.pending) != 0 {
		data = append(d.pending, data...)
		d.pending = nil
	}
	var text strings.Builder
	for len(data) != 0 {
		if !eof && !utf8.FullRune(data) {
			d.pending = bytes.Clone(data)
			break
		}
		r, n := utf8.DecodeRune(data)
		if r == utf8.RuneError && n == 1 {
			// A short prefix of a valid rune is replaced once, not byte by byte.
			for n < len(data) && !utf8.FullRune(data[:n+1]) {
				n++
			}
		}
		if d.started || r != '\ufeff' {
			text.WriteRune(r)
		}
		d.started = true
		data = data[n:]
	}
	return text.String()
}

type moeShellSpillFile struct {
	limits          *moeShellSpill
	prefix          bytes.Buffer
	bytes, newlines int64
	file            *os.File
	path            string
}

func (s *moeShellSpillFile) write(data []byte) error {
	if s.limits == nil {
		return nil
	}
	if s.file == nil {
		s.bytes += int64(len(data))
		s.newlines += int64(bytes.Count(data, []byte{'\n'}))
		lines := s.newlines
		if data[len(data)-1] != '\n' {
			lines++
		}
		if s.bytes <= s.limits.AfterBytes && lines <= s.limits.AfterLines {
			s.prefix.Write(data)
			return nil
		}
		if err := s.start(); err != nil {
			return err
		}
	}
	if _, err := s.file.Write(data); err != nil {
		return s.fail(err)
	}
	return nil
}

func (s *moeShellSpillFile) start() error {
	file, err := os.CreateTemp("", "pi-output-*.log")
	if err != nil {
		return moeShellSpillError(err)
	}
	s.file, s.path = file, file.Name()
	_, err = s.prefix.WriteTo(file)
	s.prefix = bytes.Buffer{}
	if err != nil {
		return s.fail(err)
	}
	return nil
}

func (s *moeShellSpillFile) close() error {
	if s.file != nil {
		if err := s.file.Close(); err != nil {
			return s.fail(err)
		}
	}
	return nil
}

func (s *moeShellSpillFile) fail(err error) error {
	s.file.Close()
	os.Remove(s.path)
	s.file, s.path = nil, ""
	return moeShellSpillError(err)
}

func moeShellSpillError(err error) error {
	return fmt.Errorf("failed to preserve complete shell output: %w", err)
}
