package transport

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xesterr76/vlessgram/core/config"
)

const (
	EventConnected uint32 = 1 << 0
	EventReadable  uint32 = 1 << 1
	EventWritable  uint32 = 1 << 2
	EventEOF       uint32 = 1 << 3
	EventError     uint32 = 1 << 4
)

const (
	ShutRD   int32 = 0
	ShutWR   int32 = 1
	ShutRDWR int32 = 2
)

const defaultRingCapacity = 512 * 1024

var (
	ErrWouldBlock = errors.New("operation would block")
	ErrTimeout    = errors.New("operation timed out")
	ErrClosed     = errors.New("connection closed")
)

type EventCallback func(connID uint64, events uint32, userData uintptr)

type byteRing struct {
	buf  []byte
	head int
	tail int
	size int
}

func newByteRing(capacity int) *byteRing {
	return &byteRing{buf: make([]byte, capacity)}
}

func (r *byteRing) len() int { return r.size }

func (r *byteRing) availWrite() int { return len(r.buf) - r.size }

func (r *byteRing) write(p []byte) int {
	if len(p) == 0 || r.availWrite() == 0 {
		return 0
	}
	n := len(p)
	if avail := r.availWrite(); n > avail {
		n = avail
	}
	first := len(r.buf) - r.tail
	if first > n {
		first = n
	}
	copy(r.buf[r.tail:r.tail+first], p[:first])
	if first < n {
		copy(r.buf[0:n-first], p[first:n])
	}
	r.tail = (r.tail + n) % len(r.buf)
	r.size += n
	return n
}

func (r *byteRing) read(p []byte) int {
	if len(p) == 0 || r.size == 0 {
		return 0
	}
	n := len(p)
	if n > r.size {
		n = r.size
	}
	first := len(r.buf) - r.head
	if first > n {
		first = n
	}
	copy(p[:first], r.buf[r.head:r.head+first])
	if first < n {
		copy(p[first:n], r.buf[0:n-first])
	}
	r.head = (r.head + n) % len(r.buf)
	r.size -= n
	return n
}

type errorFeedback struct {
	mu  sync.Mutex
	err error
}

func (e *errorFeedback) SubmitError(err error) {
	if err == nil {
		return
	}
	e.mu.Lock()
	if e.err == nil {
		e.err = err
	}
	e.mu.Unlock()
}

func (e *errorFeedback) Load() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.err
}

// StreamConn wraps an in-process Xray core.Dial net.Conn with bounded buffers,
// deterministic goroutine lifecycle, cancellation, timeouts, and event callbacks.
type StreamConn struct {
	id         uint64
	engine     *Engine
	conn       net.Conn
	cancel     context.CancelFunc
	errTrack   *errorFeedback
	onRelease  func()

	mu        sync.Mutex
	readCond  *sync.Cond
	writeCond *sync.Cond
	readRing  *byteRing
	writeRing *byteRing
	readEOF   bool
	readShut  bool
	writeEOF  bool
	closed    bool
	connErr   error
	lastErr   string

	cbMu       sync.Mutex
	cb         EventCallback
	cbUserData uintptr
	cbClosed   bool

	wg        sync.WaitGroup
	closeOnce sync.Once
	rxTotal   atomic.Int64
	txTotal   atomic.Int64
}

func newStreamConn(
	id uint64,
	engine *Engine,
	conn net.Conn,
	cancel context.CancelFunc,
	errTrack *errorFeedback,
	onRelease func(),
) *StreamConn {
	sc := &StreamConn{
		id:        id,
		engine:    engine,
		conn:      conn,
		cancel:    cancel,
		errTrack:  errTrack,
		onRelease: onRelease,
		readRing:  newByteRing(defaultRingCapacity),
		writeRing: newByteRing(defaultRingCapacity),
	}
	sc.readCond = sync.NewCond(&sc.mu)
	sc.writeCond = sync.NewCond(&sc.mu)

	sc.wg.Add(2)
	go sc.readPump()
	go sc.writePump()
	return sc
}

func (s *StreamConn) ID() uint64 { return s.id }

func (s *StreamConn) SetCallback(cb EventCallback, userData uintptr) {
	s.cbMu.Lock()
	if s.cbClosed {
		s.cbMu.Unlock()
		return
	}
	s.cb = cb
	s.cbUserData = userData
	s.cbMu.Unlock()

	if cb == nil {
		return
	}

	// Emit catch-up state events immediately so callers registering after handshake don't miss signals.
	var pending uint32 = EventConnected
	s.mu.Lock()
	if s.readRing.len() > 0 {
		pending |= EventReadable
	}
	if s.writeRing.availWrite() > 0 && !s.writeEOF && !s.closed {
		pending |= EventWritable
	}
	if s.connErr != nil {
		pending |= EventError
	} else if s.readEOF {
		pending |= EventEOF
	}
	s.mu.Unlock()

	s.emitEvents(pending)
}

func (s *StreamConn) emitEvents(events uint32) {
	if events == 0 {
		return
	}
	s.cbMu.Lock()
	cb := s.cb
	ud := s.cbUserData
	closed := s.cbClosed
	if !closed && cb != nil {
		cb(s.id, events, ud)
	}
	s.cbMu.Unlock()
}

func (s *StreamConn) recordError(err error) {
	if err == nil {
		return
	}
	if tracked := s.errTrack.Load(); tracked != nil {
		err = tracked
	}
	s.mu.Lock()
	if s.connErr == nil {
		s.connErr = err
		s.lastErr = config.RedactText(err.Error())
		LogDiagnostic("conn=%d error: %s", s.id, s.lastErr)
	}
	s.readCond.Broadcast()
	s.writeCond.Broadcast()
	s.mu.Unlock()
	s.emitEvents(EventError)
}

func (s *StreamConn) readPump() {
	defer s.wg.Done()
	tmp := make([]byte, 32*1024)

	for {
		n, err := s.conn.Read(tmp)
		if n > 0 {
			s.rxTotal.Add(int64(n))
			if s.engine != nil {
				s.engine.rxBytes.Add(int64(n))
			}

			offset := 0
			for offset < n {
				s.mu.Lock()
				for s.readRing.availWrite() == 0 && !s.closed && !s.readShut {
					s.readCond.Wait()
				}
				if s.closed || s.readShut {
					s.mu.Unlock()
					return
				}
				written := s.readRing.write(tmp[offset:n])
				offset += written
				s.readCond.Broadcast()
				s.mu.Unlock()

				if written > 0 {
					s.emitEvents(EventReadable)
				}
			}
		}

		if err != nil {
			if tracked := s.errTrack.Load(); tracked != nil {
				s.recordError(tracked)
				return
			}
			if errors.Is(err, io.EOF) {
				s.mu.Lock()
				s.readEOF = true
				s.readCond.Broadcast()
				s.mu.Unlock()
				s.emitEvents(EventEOF)
				return
			}
			s.mu.Lock()
			wasClosed := s.closed || s.readShut
			s.mu.Unlock()
			if wasClosed {
				return
			}
			s.recordError(err)
			return
		}
	}
}

func (s *StreamConn) writePump() {
	defer s.wg.Done()
	chunk := make([]byte, 32*1024)

	for {
		s.mu.Lock()
		for s.writeRing.len() == 0 && !s.writeEOF && !s.closed && s.connErr == nil {
			s.writeCond.Wait()
		}
		if s.closed || s.connErr != nil {
			s.mu.Unlock()
			return
		}
		if s.writeRing.len() == 0 && s.writeEOF {
			s.mu.Unlock()
			if cw, ok := s.conn.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
			return
		}
		wasFull := s.writeRing.availWrite() == 0
		n := s.writeRing.read(chunk)
		s.writeCond.Broadcast()
		s.mu.Unlock()

		if wasFull && n > 0 {
			s.emitEvents(EventWritable)
		}

		written := 0
		for written < n {
			w, err := s.conn.Write(chunk[written:n])
			if w > 0 {
				written += w
				s.txTotal.Add(int64(w))
				if s.engine != nil {
					s.engine.txBytes.Add(int64(w))
				}
			}
			if err != nil {
				s.mu.Lock()
				wasClosed := s.closed
				s.mu.Unlock()
				if !wasClosed {
					s.recordError(err)
				}
				return
			}
		}
	}
}

// Read drains bytes from the bounded read buffer.
// When timeoutMs == 0, it behaves non-blocking and returns ErrWouldBlock if empty.
func (s *StreamConn) Read(dst []byte, timeoutMs uint32) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}

	var timer *time.Timer
	if timeoutMs > 0 {
		timer = time.AfterFunc(time.Duration(timeoutMs)*time.Millisecond, func() {
			s.mu.Lock()
			s.readCond.Broadcast()
			s.mu.Unlock()
		})
		defer timer.Stop()
	}
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)

	s.mu.Lock()
	defer s.mu.Unlock()

	for {
		if s.readRing.len() > 0 {
			n := s.readRing.read(dst)
			s.readCond.Broadcast()
			return n, nil
		}
		if s.connErr != nil {
			return 0, s.connErr
		}
		if s.readEOF {
			return 0, io.EOF
		}
		if s.closed || s.readShut {
			return 0, ErrClosed
		}
		if timeoutMs == 0 {
			return 0, ErrWouldBlock
		}
		if time.Now().After(deadline) {
			return 0, ErrTimeout
		}
		s.readCond.Wait()
	}
}

// Write queues bytes into the bounded write buffer (supporting partial writes).
// When timeoutMs == 0, it writes up to available buffer space or returns ErrWouldBlock.
func (s *StreamConn) Write(src []byte, timeoutMs uint32) (int, error) {
	if len(src) == 0 {
		return 0, nil
	}

	var timer *time.Timer
	if timeoutMs > 0 {
		timer = time.AfterFunc(time.Duration(timeoutMs)*time.Millisecond, func() {
			s.mu.Lock()
			s.writeCond.Broadcast()
			s.mu.Unlock()
		})
		defer timer.Stop()
	}
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)

	s.mu.Lock()
	defer s.mu.Unlock()

	for {
		if s.connErr != nil {
			return 0, s.connErr
		}
		if s.closed || s.writeEOF {
			return 0, ErrClosed
		}
		if s.writeRing.availWrite() > 0 {
			n := s.writeRing.write(src)
			s.writeCond.Broadcast()
			return n, nil
		}
		if timeoutMs == 0 {
			return 0, ErrWouldBlock
		}
		if time.Now().After(deadline) {
			return 0, ErrTimeout
		}
		s.writeCond.Wait()
	}
}

func (s *StreamConn) Shutdown(how int32) error {
	s.mu.Lock()
	switch how {
	case ShutRD:
		s.readShut = true
		s.readCond.Broadcast()
	case ShutWR:
		s.writeEOF = true
		s.writeCond.Broadcast()
	case ShutRDWR:
		s.readShut = true
		s.writeEOF = true
		s.readCond.Broadcast()
		s.writeCond.Broadcast()
	default:
		s.mu.Unlock()
		return errors.New("invalid shutdown mode")
	}
	s.mu.Unlock()

	if how == ShutRDWR {
		return s.Close()
	}
	return nil
}

func (s *StreamConn) Close() error {
	s.closeOnce.Do(func() {
		// Unregister callback synchronously before closing underlying resources.
		s.cbMu.Lock()
		s.cbClosed = true
		s.cb = nil
		s.cbUserData = 0
		s.cbMu.Unlock()

		s.mu.Lock()
		s.closed = true
		s.readCond.Broadcast()
		s.writeCond.Broadcast()
		s.mu.Unlock()

		if s.cancel != nil {
			s.cancel()
		}
		if s.conn != nil {
			_ = s.conn.Close()
		}

		s.wg.Wait()

		if s.onRelease != nil {
			s.onRelease()
		}
	})
	return nil
}

func (s *StreamConn) LastError() string {
	if tracked := s.errTrack.Load(); tracked != nil {
		return config.RedactText(tracked.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}
