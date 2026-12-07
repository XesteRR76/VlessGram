package main

/*
#include <stdint.h>
#include <stddef.h>
#include <stdlib.h>

typedef uint64_t vless_engine_t;
typedef uint64_t vless_conn_t;
typedef void (*vless_event_cb)(vless_conn_t conn, uint32_t events, uintptr_t user_data);

static inline void vless_call_event_cb(vless_event_cb cb, vless_conn_t conn, uint32_t events, uintptr_t user_data) {
    if (cb != NULL) {
        cb(conn, events, user_data);
    }
}
*/
import "C"

import (
	"encoding/json"
	"errors"
	"io"
	"sync"
	"unsafe"

	"github.com/xesterr76/vlessgram/core/config"
	"github.com/xesterr76/vlessgram/core/transport"
)

const (
	vlessOK             int32 = 0
	vlessErrInvalidArg  int32 = -1
	vlessErrInvalidHnd  int32 = -3
	vlessErrConfig      int32 = -4
	vlessErrConnect     int32 = -5
	vlessErrTimeout     int32 = -6
	vlessErrEOF         int32 = -7
	vlessErrWouldBlock  int32 = -8
	vlessErrClosed      int32 = -10
	vlessErrInternal    int32 = -11
	vlessErrBufTooSmall int32 = -12
)

var (
	versionOnce sync.Once
	versionCStr *C.char
)

func main() {}

func writeCString(dst *C.char, capBytes int32, text string) int32 {
	if dst == nil || capBytes <= 0 {
		return vlessErrInvalidArg
	}
	out := unsafe.Slice((*byte)(unsafe.Pointer(dst)), int(capBytes))
	maxCopy := int(capBytes) - 1
	if len(text) > maxCopy {
		copy(out[:maxCopy], text[:maxCopy])
		out[maxCopy] = 0
		return vlessErrBufTooSmall
	}
	copy(out[:len(text)], text)
	out[len(text)] = 0
	return vlessOK
}

//export vless_core_init
func vless_core_init() C.int32_t {
	if err := transport.Init(); err != nil {
		transport.SetGlobalLastError(err)
		return C.int32_t(vlessErrInternal)
	}
	return C.int32_t(vlessOK)
}

//export vless_core_create
func vless_core_create() C.vless_engine_t {
	eng, err := transport.NewEngine()
	if err != nil {
		transport.SetGlobalLastError(err)
		return 0
	}
	return C.vless_engine_t(eng.ID())
}

//export vless_core_validate_config
func vless_core_validate_config(
	configInput *C.char,
	outNormalizedJSON *C.char,
	outJSONCap C.int32_t,
	outErr *C.char,
	outErrCap C.int32_t,
) C.int32_t {
	if configInput == nil {
		if outErr != nil && outErrCap > 0 {
			writeCString(outErr, int32(outErrCap), "null configuration input")
		}
		return C.int32_t(vlessErrInvalidArg)
	}
	p, err := config.ParseInput(C.GoString(configInput))
	if err != nil {
		transport.SetGlobalLastError(err)
		if outErr != nil && outErrCap > 0 {
			writeCString(outErr, int32(outErrCap), config.RedactText(err.Error()))
		}
		return C.int32_t(vlessErrConfig)
	}
	if outErr != nil && outErrCap > 0 {
		writeCString(outErr, int32(outErrCap), "")
	}
	if outNormalizedJSON != nil && outJSONCap > 0 {
		b, err := json.Marshal(p)
		if err != nil {
			return C.int32_t(vlessErrInternal)
		}
		rc := writeCString(outNormalizedJSON, int32(outJSONCap), string(b))
		if rc != vlessOK {
			return C.int32_t(rc)
		}
	}
	return C.int32_t(vlessOK)
}

//export vless_core_parse_link
func vless_core_parse_link(
	input *C.char,
	outJSON *C.char,
	outJSONCap C.int32_t,
	outErr *C.char,
	outErrCap C.int32_t,
) C.int32_t {
	if input == nil || outJSON == nil || outJSONCap <= 0 {
		return C.int32_t(vlessErrInvalidArg)
	}
	profiles, err := config.ParseBatch(C.GoString(input))
	if err != nil {
		transport.SetGlobalLastError(err)
		if outErr != nil && outErrCap > 0 {
			writeCString(outErr, int32(outErrCap), config.RedactText(err.Error()))
		}
		return C.int32_t(vlessErrConfig)
	}
	if outErr != nil && outErrCap > 0 {
		writeCString(outErr, int32(outErrCap), "")
	}
	b, err := json.Marshal(profiles)
	if err != nil {
		return C.int32_t(vlessErrInternal)
	}
	return C.int32_t(writeCString(outJSON, int32(outJSONCap), string(b)))
}

//export vless_core_build_link
func vless_core_build_link(
	profileJSON *C.char,
	outLink *C.char,
	outLinkCap C.int32_t,
	outErr *C.char,
	outErrCap C.int32_t,
) C.int32_t {
	if profileJSON == nil || outLink == nil || outLinkCap <= 0 {
		return C.int32_t(vlessErrInvalidArg)
	}
	p, err := config.ParseJSONProfile(C.GoString(profileJSON))
	if err != nil {
		if outErr != nil && outErrCap > 0 {
			writeCString(outErr, int32(outErrCap), config.RedactText(err.Error()))
		}
		return C.int32_t(vlessErrConfig)
	}
	link, err := p.BuildShareLink()
	if err != nil {
		if outErr != nil && outErrCap > 0 {
			writeCString(outErr, int32(outErrCap), config.RedactText(err.Error()))
		}
		return C.int32_t(vlessErrConfig)
	}
	if outErr != nil && outErrCap > 0 {
		writeCString(outErr, int32(outErrCap), "")
	}
	return C.int32_t(writeCString(outLink, int32(outLinkCap), link))
}

//export vless_core_apply_config
func vless_core_apply_config(engine C.vless_engine_t, configInput *C.char) C.int32_t {
	eng := transport.GetEngine(uint64(engine))
	if eng == nil {
		return C.int32_t(vlessErrInvalidHnd)
	}
	if configInput == nil {
		return C.int32_t(vlessErrInvalidArg)
	}
	if err := eng.ApplyConfig(C.GoString(configInput)); err != nil {
		return C.int32_t(vlessErrConfig)
	}
	return C.int32_t(vlessOK)
}

//export vless_core_set_dns_servers
func vless_core_set_dns_servers(csvServers *C.char) C.int32_t {
	raw := ""
	if csvServers != nil {
		raw = C.GoString(csvServers)
	}
	if err := transport.SetDNSServers(raw); err != nil {
		transport.SetGlobalLastError(err)
		return C.int32_t(vlessErrConfig)
	}
	return C.int32_t(vlessOK)
}

//export vless_core_connect
func vless_core_connect(
	engine C.vless_engine_t,
	targetHost *C.char,
	targetPort C.uint16_t,
	overrideConfig *C.char,
	timeoutMs C.uint32_t,
) C.vless_conn_t {
	eng := transport.GetEngine(uint64(engine))
	if eng == nil || targetHost == nil || targetPort == 0 {
		return 0
	}
	overrideStr := ""
	if overrideConfig != nil {
		overrideStr = C.GoString(overrideConfig)
	}
	sc, err := eng.Connect(C.GoString(targetHost), uint16(targetPort), overrideStr, uint32(timeoutMs))
	if err != nil {
		return 0
	}
	return C.vless_conn_t(sc.ID())
}

//export vless_core_set_event_callback
func vless_core_set_event_callback(conn C.vless_conn_t, cb C.vless_event_cb, userData C.uintptr_t) C.int32_t {
	sc := transport.GetConn(uint64(conn))
	if sc == nil {
		return C.int32_t(vlessErrInvalidHnd)
	}
	if cb == nil {
		sc.SetCallback(nil, 0)
		return C.int32_t(vlessOK)
	}
	cCb := cb
	cUD := uintptr(userData)
	sc.SetCallback(func(connID uint64, events uint32, _ uintptr) {
		C.vless_call_event_cb(cCb, C.vless_conn_t(connID), C.uint32_t(events), C.uintptr_t(cUD))
	}, cUD)
	return C.int32_t(vlessOK)
}

//export vless_core_read
func vless_core_read(conn C.vless_conn_t, buf *C.uint8_t, cap C.int32_t, timeoutMs C.uint32_t) C.int32_t {
	if buf == nil || cap <= 0 {
		return C.int32_t(vlessErrInvalidArg)
	}
	sc := transport.GetConn(uint64(conn))
	if sc == nil {
		return C.int32_t(vlessErrInvalidHnd)
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(buf)), int(cap))
	n, err := sc.Read(dst, uint32(timeoutMs))
	if err == nil {
		return C.int32_t(n)
	}
	switch {
	case errors.Is(err, transport.ErrWouldBlock):
		return C.int32_t(vlessErrWouldBlock)
	case errors.Is(err, transport.ErrTimeout):
		return C.int32_t(vlessErrTimeout)
	case errors.Is(err, io.EOF):
		return C.int32_t(vlessErrEOF)
	case errors.Is(err, transport.ErrClosed):
		return C.int32_t(vlessErrClosed)
	default:
		transport.SetGlobalLastError(err)
		return C.int32_t(vlessErrConnect)
	}
}

//export vless_core_write
func vless_core_write(conn C.vless_conn_t, data *C.uint8_t, length C.int32_t, timeoutMs C.uint32_t) C.int32_t {
	if data == nil || length < 0 {
		return C.int32_t(vlessErrInvalidArg)
	}
	if length == 0 {
		return 0
	}
	sc := transport.GetConn(uint64(conn))
	if sc == nil {
		return C.int32_t(vlessErrInvalidHnd)
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(data)), int(length))
	n, err := sc.Write(src, uint32(timeoutMs))
	if err == nil {
		return C.int32_t(n)
	}
	switch {
	case errors.Is(err, transport.ErrWouldBlock):
		return C.int32_t(vlessErrWouldBlock)
	case errors.Is(err, transport.ErrTimeout):
		return C.int32_t(vlessErrTimeout)
	case errors.Is(err, transport.ErrClosed):
		return C.int32_t(vlessErrClosed)
	default:
		transport.SetGlobalLastError(err)
		return C.int32_t(vlessErrConnect)
	}
}

//export vless_core_shutdown
func vless_core_shutdown(conn C.vless_conn_t, how C.int32_t) C.int32_t {
	sc := transport.GetConn(uint64(conn))
	if sc == nil {
		return C.int32_t(vlessErrInvalidHnd)
	}
	if err := sc.Shutdown(int32(how)); err != nil {
		return C.int32_t(vlessErrInvalidArg)
	}
	return C.int32_t(vlessOK)
}

//export vless_core_close
func vless_core_close(conn C.vless_conn_t) C.int32_t {
	sc := transport.GetConn(uint64(conn))
	if sc == nil {
		return C.int32_t(vlessErrInvalidHnd)
	}
	_ = sc.Close()
	return C.int32_t(vlessOK)
}

//export vless_core_destroy
func vless_core_destroy(engine C.vless_engine_t) C.int32_t {
	eng := transport.GetEngine(uint64(engine))
	if eng == nil {
		return C.int32_t(vlessErrInvalidHnd)
	}
	_ = eng.Destroy()
	return C.int32_t(vlessOK)
}

//export vless_core_probe
func vless_core_probe(
	engine C.vless_engine_t,
	configInput *C.char,
	targetHost *C.char,
	targetPort C.uint16_t,
	timeoutMs C.uint32_t,
	outReportJSON *C.char,
	outCap C.int32_t,
) C.int32_t {
	eng := transport.GetEngine(uint64(engine))
	if eng == nil || configInput == nil || outReportJSON == nil || outCap <= 0 {
		return C.int32_t(vlessErrInvalidArg)
	}
	host := ""
	if targetHost != nil {
		host = C.GoString(targetHost)
	}
	repJSON, probeErr := eng.ProbeProfile(C.GoString(configInput), host, uint16(targetPort), uint32(timeoutMs))
	rc := writeCString(outReportJSON, int32(outCap), repJSON)
	if rc != vlessOK {
		return C.int32_t(rc)
	}
	if probeErr != nil {
		transport.SetGlobalLastError(probeErr)
		return C.int32_t(vlessErrConnect)
	}
	return C.int32_t(vlessOK)
}

//export vless_core_get_stats
func vless_core_get_stats(engine C.vless_engine_t, outJSON *C.char, outCap C.int32_t) C.int32_t {
	eng := transport.GetEngine(uint64(engine))
	if eng == nil || outJSON == nil || outCap <= 0 {
		return C.int32_t(vlessErrInvalidArg)
	}
	s, err := eng.StatsJSON()
	if err != nil {
		return C.int32_t(vlessErrInternal)
	}
	return C.int32_t(writeCString(outJSON, int32(outCap), s))
}

//export vless_core_get_logs
func vless_core_get_logs(outBuf *C.char, outCap C.int32_t) C.int32_t {
	if outBuf == nil || outCap <= 0 {
		return C.int32_t(vlessErrInvalidArg)
	}
	return C.int32_t(writeCString(outBuf, int32(outCap), transport.GetLogs()))
}

//export vless_core_get_last_error
func vless_core_get_last_error(handle C.uint64_t, outBuf *C.char, outCap C.int32_t) C.int32_t {
	if outBuf == nil || outCap <= 0 {
		return C.int32_t(vlessErrInvalidArg)
	}
	return C.int32_t(writeCString(outBuf, int32(outCap), transport.GetLastError(uint64(handle))))
}

//export vless_core_get_version
func vless_core_get_version() *C.char {
	versionOnce.Do(func() {
		versionCStr = C.CString(transport.VersionString())
	})
	return versionCStr
}
