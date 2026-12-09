package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	xrayNet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/infra/conf"
	_ "github.com/xtls/xray-core/main/distro/all"

	"github.com/xesterr76/vlessgram/core/config"
)

const CoreVersion = "vlessgram-core/0.1.0 (Xray-core "

var (
	initOnce sync.Once
	initErr  error

	globalMu       sync.Mutex
	sharedInstance *core.Instance
	engineRefCount int

	handleSeq atomic.Uint64

	enginesMu sync.RWMutex
	engines   = make(map[uint64]*Engine)

	connsMu sync.RWMutex
	conns   = make(map[uint64]*StreamConn)

	globalLastErrMu sync.RWMutex
	globalLastErr   string
)

func SetGlobalLastError(err error) {
	globalLastErrMu.Lock()
	if err == nil {
		globalLastErr = ""
	} else {
		globalLastErr = config.RedactText(err.Error())
	}
	globalLastErrMu.Unlock()
}

func GetLastError(handle uint64) string {
	if handle != 0 {
		if c := GetConn(handle); c != nil {
			if msg := c.LastError(); msg != "" {
				return msg
			}
		}
		if e := GetEngine(handle); e != nil {
			e.mu.RLock()
			msg := e.lastErr
			e.mu.RUnlock()
			if msg != "" {
				return msg
			}
		}
	}
	globalLastErrMu.RLock()
	defer globalLastErrMu.RUnlock()
	return globalLastErr
}

func VersionString() string {
	return CoreVersion + core.Version() + ")"
}

// Init initializes global process-level bridge facilities.
func Init() error {
	initOnce.Do(func() {
		initLogHandler()
		LogDiagnostic("vless-core initialized: %s", VersionString())
	})
	return initErr
}

// Engine manages an active VLESS outbound profile backed by the single process-wide Xray instance.
type Engine struct {
	id            uint64
	mu            sync.RWMutex
	activeTag     string
	activeProfile *config.Profile
	generation    atomic.Uint64
	lastErr       string
	closed        bool

	activeConns atomic.Int64
	rxBytes     atomic.Int64
	txBytes     atomic.Int64
}

type StatsSnapshot struct {
	ActiveConnections int64  `json:"activeConnections"`
	TotalRxBytes      int64  `json:"totalRxBytes"`
	TotalTxBytes      int64  `json:"totalTxBytes"`
	ActiveProfile     string `json:"activeProfile,omitempty"`
	XrayVersion       string `json:"xrayVersion"`
}

func ensureSharedInstanceLocked() (*core.Instance, error) {
	if sharedInstance != nil {
		return sharedInstance, nil
	}

	baseConf := &conf.Config{
		LogConfig: &conf.LogConfig{
			LogLevel: "warning",
			ErrorLog: "none",
		},
		Stats: &conf.StatsConfig{},
		Policy: &conf.PolicyConfig{
			System: &conf.SystemPolicy{
				StatsOutboundUplink:   true,
				StatsOutboundDownlink: true,
			},
		},
	}
	pbConf, err := baseConf.Build()
	if err != nil {
		return nil, fmt.Errorf("failed to build base Xray config: %w", err)
	}
	inst, err := core.New(pbConf)
	if err != nil {
		return nil, fmt.Errorf("failed to create Xray instance: %w", err)
	}
	if err := inst.Start(); err != nil {
		_ = inst.Close()
		return nil, fmt.Errorf("failed to start Xray instance: %w", err)
	}

	// Re-register redacted diagnostic log handler after Xray startup.
	initLogHandler()
	sharedInstance = inst
	return sharedInstance, nil
}

func NewEngine() (*Engine, error) {
	if err := Init(); err != nil {
		return nil, err
	}

	globalMu.Lock()
	if _, err := ensureSharedInstanceLocked(); err != nil {
		globalMu.Unlock()
		SetGlobalLastError(err)
		return nil, err
	}
	engineRefCount++
	globalMu.Unlock()

	eng := &Engine{
		id: handleSeq.Add(1),
	}
	enginesMu.Lock()
	engines[eng.id] = eng
	enginesMu.Unlock()
	return eng, nil
}

func GetEngine(id uint64) *Engine {
	enginesMu.RLock()
	defer enginesMu.RUnlock()
	return engines[id]
}

func GetConn(id uint64) *StreamConn {
	connsMu.RLock()
	defer connsMu.RUnlock()
	return conns[id]
}

func (e *Engine) ID() uint64 { return e.id }

func (e *Engine) setError(err error) {
	msg := ""
	if err != nil {
		msg = config.RedactText(err.Error())
	}
	e.mu.Lock()
	e.lastErr = msg
	e.mu.Unlock()
	SetGlobalLastError(err)
}

func (e *Engine) ApplyConfig(configInput string) error {
	profile, err := config.ParseInput(configInput)
	if err != nil {
		e.setError(err)
		return err
	}
	return e.ApplyProfile(profile)
}

func (e *Engine) ApplyProfile(profile *config.Profile) error {
	if profile == nil {
		err := errors.New("nil VLESS profile")
		e.setError(err)
		return err
	}
	if err := profile.NormalizeAndValidate(); err != nil {
		e.setError(err)
		return err
	}

	gen := e.generation.Add(1)
	newTag := fmt.Sprintf("vless-active-%d-%d", e.id, gen)
	outboundCfg, err := profile.BuildXrayOutboundConfig(newTag)
	if err != nil {
		e.setError(err)
		return err
	}

	globalMu.Lock()
	inst, err := ensureSharedInstanceLocked()
	if err != nil {
		globalMu.Unlock()
		e.setError(err)
		return err
	}
	if err := core.AddOutboundHandler(inst, outboundCfg); err != nil {
		globalMu.Unlock()
		e.setError(err)
		return err
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		if obm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok {
			_ = obm.RemoveHandler(context.Background(), newTag)
		}
		globalMu.Unlock()
		return ErrClosed
	}
	oldTag := e.activeTag
	e.activeTag = newTag
	e.activeProfile = profile
	e.lastErr = ""
	e.mu.Unlock()

	if oldTag != "" {
		if obm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok {
			if h := obm.GetHandler(oldTag); h != nil {
				_ = obm.RemoveHandler(context.Background(), oldTag)
				_ = h.Close()
			}
		}
	}
	globalMu.Unlock()

	SetGlobalLastError(nil)
	LogDiagnostic("applied VLESS config: %s", profile.Redact())
	return nil
}

func (e *Engine) Connect(targetHost string, targetPort uint16, overrideConfig string, timeoutMs uint32) (*StreamConn, error) {
	if strings.TrimSpace(targetHost) == "" || targetPort == 0 {
		err := errors.New("invalid target host or port")
		e.setError(err)
		return nil, err
	}

	var inst *core.Instance
	var outboundTag string
	var cleanupTag string

	globalMu.Lock()
	var err error
	inst, err = ensureSharedInstanceLocked()
	if err != nil {
		globalMu.Unlock()
		e.setError(err)
		return nil, err
	}

	if strings.TrimSpace(overrideConfig) != "" {
		p, err := config.ParseInput(overrideConfig)
		if err != nil {
			globalMu.Unlock()
			e.setError(err)
			return nil, err
		}
		cleanupTag = fmt.Sprintf("vless-override-%d-%d", e.id, handleSeq.Add(1))
		obCfg, err := p.BuildXrayOutboundConfig(cleanupTag)
		if err != nil {
			globalMu.Unlock()
			e.setError(err)
			return nil, err
		}
		if err := core.AddOutboundHandler(inst, obCfg); err != nil {
			globalMu.Unlock()
			e.setError(err)
			return nil, err
		}
		outboundTag = cleanupTag
	} else {
		e.mu.RLock()
		if e.closed {
			e.mu.RUnlock()
			globalMu.Unlock()
			return nil, ErrClosed
		}
		outboundTag = e.activeTag
		e.mu.RUnlock()
		if outboundTag == "" {
			globalMu.Unlock()
			err := errors.New("no VLESS outbound configuration applied")
			e.setError(err)
			return nil, err
		}
	}
	globalMu.Unlock()

	dest := xrayNet.Destination{
		Network: xrayNet.Network_TCP,
		Address: xrayNet.ParseAddress(strings.Trim(strings.TrimSpace(targetHost), "[]")),
		Port:    xrayNet.Port(targetPort),
	}

	dialTimeout := 15 * time.Second
	if timeoutMs > 0 {
		dialTimeout = time.Duration(timeoutMs) * time.Millisecond
	}
	dialCtx, cancel := context.WithCancel(context.Background())
	// Timeout applies to initial dial phase when explicitly specified via deadline timer.
	errTracker := &errorFeedback{}
	dialCtx = session.TrackedConnectionError(dialCtx, errTracker)
	dialCtx = session.SetForcedOutboundTagToContext(dialCtx, outboundTag)
	dialTimer := time.AfterFunc(dialTimeout, cancel)

	netConn, err := core.Dial(dialCtx, inst, dest)
	if !dialTimer.Stop() {
		cancel()
		if netConn != nil {
			_ = netConn.Close()
			netConn = nil
		}
		if err == nil {
			err = context.DeadlineExceeded
		}
	}
	if err != nil {
		cancel()
		if cleanupTag != "" {
			if obm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok {
				if h := obm.GetHandler(cleanupTag); h != nil {
					_ = obm.RemoveHandler(context.Background(), cleanupTag)
					_ = h.Close()
				}
			}
		}
		e.setError(err)
		return nil, err
	}

	connID := handleSeq.Add(1)
	e.activeConns.Add(1)

	sc := newStreamConn(connID, e, netConn, cancel, errTracker, func() {
		e.activeConns.Add(-1)
		connsMu.Lock()
		delete(conns, connID)
		connsMu.Unlock()
		if cleanupTag != "" {
			globalMu.Lock()
			if sharedInstance != nil {
				if obm, ok := sharedInstance.GetFeature(outbound.ManagerType()).(outbound.Manager); ok {
					if h := obm.GetHandler(cleanupTag); h != nil {
						_ = obm.RemoveHandler(context.Background(), cleanupTag)
						_ = h.Close()
					}
				}
			}
			globalMu.Unlock()
		}
	})

	connsMu.Lock()
	conns[connID] = sc
	connsMu.Unlock()

	return sc, nil
}

func (e *Engine) StatsJSON() (string, error) {
	e.mu.RLock()
	name := ""
	if e.activeProfile != nil {
		name = e.activeProfile.Redact()
	}
	e.mu.RUnlock()

	snap := StatsSnapshot{
		ActiveConnections: e.activeConns.Load(),
		TotalRxBytes:      e.rxBytes.Load(),
		TotalTxBytes:      e.txBytes.Load(),
		ActiveProfile:     name,
		XrayVersion:       core.Version(),
	}
	b, err := json.Marshal(snap)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (e *Engine) Destroy() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	tag := e.activeTag
	e.activeTag = ""
	e.mu.Unlock()

	enginesMu.Lock()
	delete(engines, e.id)
	enginesMu.Unlock()

	// Close all live connections belonging to this engine.
	connsMu.RLock()
	var toClose []*StreamConn
	for _, c := range conns {
		if c.engine == e {
			toClose = append(toClose, c)
		}
	}
	connsMu.RUnlock()
	for _, c := range toClose {
		_ = c.Close()
	}

	globalMu.Lock()
	if sharedInstance != nil && tag != "" {
		if obm, ok := sharedInstance.GetFeature(outbound.ManagerType()).(outbound.Manager); ok {
			if h := obm.GetHandler(tag); h != nil {
				_ = obm.RemoveHandler(context.Background(), tag)
				_ = h.Close()
			}
		}
	}
	if engineRefCount > 0 {
		engineRefCount--
	}
	if engineRefCount == 0 && sharedInstance != nil {
		_ = sharedInstance.Close()
		sharedInstance = nil
	}
	globalMu.Unlock()
	return nil
}

func formatHostPort(host string, port uint16) string {
	return net.JoinHostPort(strings.Trim(strings.TrimSpace(host), "[]"), strconv.Itoa(int(port)))
}
