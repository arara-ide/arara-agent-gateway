package preview

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/arara-ide/arara-agent-gateway/internal/docker"
	"github.com/arara-ide/arara-agent-gateway/internal/github"
)

const (
	containerLabel     = "aag.preview"
	lifetime           = 10 * time.Minute
	idleTimeout        = 2 * time.Minute
	startTimeout       = 25 * time.Second
	maxConcurrentReads = 4
	maxResponseBytes   = 2 << 20
)

var (
	ErrInvalidFiles     = errors.New("invalid preview files")
	ErrInvalidPath      = errors.New("invalid preview path")
	ErrBusy             = errors.New("preview capacity reached")
	ErrNotFound         = errors.New("preview not found")
	ErrStarting         = errors.New("preview is starting")
	ErrRuntime          = errors.New("preview runtime failed")
	ErrResponseTooLarge = errors.New("preview response exceeds limit")
)

type engine interface {
	CreateContainer(context.Context, docker.ContainerSpec) (string, error)
	StartContainer(context.Context, string) error
	RemoveContainer(context.Context, string) error
	ListContainers(context.Context, string) ([]docker.ContainerInfo, error)
	InspectContainer(context.Context, string) (docker.ContainerInfo, error)
	Exec(context.Context, docker.ExecSpec) (docker.Process, error)
}

type session struct {
	key, container string
	expires, idle  time.Time
	timer          *time.Timer
	ready, closing bool
	reads          int
}

type Manager struct {
	engine                    engine
	image, runtime, namespace string
	mu                        sync.Mutex
	sessions                  map[string]*session
	loading                   bool
	maxActive                 int
}

type Response struct {
	Status        int    `json:"status"`
	ContentType   string `json:"contentType"`
	ContentBase64 string `json:"contentBase64"`
}

func New(engine engine, image, runtime, namespace string, maxActive int) *Manager {
	return &Manager{engine: engine, image: image, runtime: runtime, namespace: namespace, maxActive: maxActive, sessions: make(map[string]*session)}
}

func (m *Manager) Reconcile(ctx context.Context) error {
	containers, err := m.engine.ListContainers(ctx, containerLabel+"="+m.namespace)
	if err != nil {
		return err
	}
	for _, container := range containers {
		if err := m.engine.RemoveContainer(ctx, container.ID); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var failures error
	for scope, s := range m.sessions {
		if s.timer != nil {
			s.timer.Stop()
		}
		failures = errors.Join(failures, m.engine.RemoveContainer(ctx, s.container))
		delete(m.sessions, scope)
	}
	return failures
}

func (m *Manager) Start(ctx context.Context, scope, key string, load func() ([]github.ExportFile, error)) error {
	m.mu.Lock()
	if m.loading || m.sessions[scope] != nil || len(m.sessions) >= m.maxActive {
		m.mu.Unlock()
		return ErrBusy
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		m.mu.Unlock()
		return ErrRuntime
	}
	s := &session{key: key, container: "aag-preview-" + hex.EncodeToString(nonce[:])}
	m.sessions[scope], m.loading = s, true
	m.mu.Unlock()

	created := false
	ready := false
	defer func() {
		m.mu.Lock()
		m.loading = false
		if !ready {
			if created {
				m.schedule(scope, s, 0)
			} else {
				delete(m.sessions, scope)
			}
		}
		m.mu.Unlock()
	}()
	files, err := load()
	if err != nil {
		return err
	}
	body, err := archive(files)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	created = true
	if _, err := m.engine.CreateContainer(ctx, m.spec(s.container)); err != nil {
		return ErrRuntime
	}
	if err := m.engine.StartContainer(ctx, s.container); err != nil {
		return ErrRuntime
	}
	if err := m.install(ctx, s.container, body); err != nil {
		return err
	}

	m.mu.Lock()
	now := time.Now()
	s.ready, ready = true, true
	s.expires, s.idle = now.Add(lifetime), now.Add(idleTimeout)
	m.schedule(scope, s, idleTimeout)
	m.mu.Unlock()
	return nil
}

func (m *Manager) spec(name string) docker.ContainerSpec {
	return docker.ContainerSpec{
		Name: name, Image: m.image, Runtime: m.runtime, User: "1000:1000",
		Network: "none", AutoRemove: true, Memory: 256 << 20, NanoCPUs: 500_000_000, Pids: 64,
		Labels: map[string]string{containerLabel: m.namespace},
		Tmpfs:  map[string]string{"/tmp": "rw,nosuid,nodev,size=72m,mode=1777"},
		Cmd:    []string{"node", "-e", launcher, projectDir, readyMarker, port, strconv.FormatInt(lifetime.Milliseconds(), 10)},
	}
}

func (m *Manager) install(ctx context.Context, container string, body []byte) error {
	res, err := docker.Output(ctx, m.engine, docker.ExecSpec{
		Container: container,
		Cmd:       []string{"/bin/sh", "-c", `mkdir -p "$1" && tar -xf - -C "$1" --no-same-owner --no-same-permissions && touch "$2"`, "preview", projectDir, readyMarker},
	}, body, 1024)
	if err != nil || res.ExitCode != 0 {
		return ErrRuntime
	}
	return nil
}

func (m *Manager) Read(ctx context.Context, scope, key, path string) (Response, error) {
	if !validRequestPath(path) {
		return Response{}, ErrInvalidPath
	}
	m.mu.Lock()
	s := m.sessions[scope]
	now := time.Now()
	if s == nil || s.key != key || s.closing || !s.ready || !now.Before(s.idle) || !now.Before(s.expires) {
		m.mu.Unlock()
		return Response{}, ErrNotFound
	}
	if s.reads >= maxConcurrentReads {
		m.mu.Unlock()
		return Response{}, ErrBusy
	}
	s.reads++
	m.mu.Unlock()

	ctx, cancel := context.WithDeadline(ctx, earlier(now.Add(6*time.Second), s.expires))
	defer cancel()
	response, err := m.read(ctx, s.container, path)
	m.mu.Lock()
	defer m.mu.Unlock()
	s.reads--
	if m.sessions[scope] != s || s.closing {
		return Response{}, ErrNotFound
	}
	if err == nil || errors.Is(err, ErrStarting) {
		now = time.Now()
		s.idle = earlier(now.Add(idleTimeout), s.expires)
		m.schedule(scope, s, time.Until(s.idle))
	}
	return response, err
}

func (m *Manager) read(ctx context.Context, container, path string) (Response, error) {
	spec := docker.ExecSpec{Container: container, Cmd: []string{"node", "-e", readResponse, port, path, strconv.Itoa(maxResponseBytes)}}
	result, err := docker.Output(ctx, m.engine, spec, nil, (maxResponseBytes+2)/3*4+1024)
	if err != nil {
		return Response{}, ErrRuntime
	}
	switch result.ExitCode {
	case 2:
		if state, err := m.engine.InspectContainer(ctx, container); err == nil && state.Running {
			return Response{}, ErrStarting
		}
		return Response{}, ErrRuntime
	case 3:
		return Response{}, ErrResponseTooLarge
	case 0:
	default:
		return Response{}, ErrRuntime
	}
	var response Response
	if err := json.Unmarshal([]byte(result.Stdout), &response); err != nil || response.Status < 200 || response.Status > 599 {
		return Response{}, ErrRuntime
	}
	if body, err := base64.StdEncoding.Strict().DecodeString(response.ContentBase64); err != nil || len(body) > maxResponseBytes {
		return Response{}, ErrRuntime
	}
	return response, nil
}

func validRequestPath(value string) bool {
	if len(value) > 2048 || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") ||
		strings.Contains(value, `\`) || strings.ContainsFunc(value, unicode.IsControl) {
		return false
	}
	_, err := url.ParseRequestURI(value)
	return err == nil
}

func (m *Manager) Stop(ctx context.Context, scope, key string) error {
	return m.stop(ctx, scope, key, nil)
}

func (m *Manager) stop(ctx context.Context, scope, key string, expired *session) error {
	m.mu.Lock()
	s := m.sessions[scope]
	if s == nil || s.key != key {
		m.mu.Unlock()
		return nil
	}
	if expired != nil && (s != expired || (s.ready && time.Now().Before(s.idle))) {
		m.mu.Unlock()
		return nil
	}
	if !s.ready && s.timer == nil {
		m.mu.Unlock()
		return ErrBusy
	}
	if s.closing {
		m.mu.Unlock()
		return ErrBusy
	}
	s.closing = true
	s.timer.Stop()
	m.mu.Unlock()

	err := m.engine.RemoveContainer(ctx, s.container)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		s.closing, s.ready = false, false
		m.schedule(scope, s, 15*time.Second)
		return ErrRuntime
	}
	delete(m.sessions, scope)
	return nil
}

func (m *Manager) schedule(scope string, s *session, delay time.Duration) {
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(delay, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = m.stop(ctx, scope, s.key, s)
	})
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

var scopePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func ValidID(value string) bool {
	return scopePattern.MatchString(value)
}
