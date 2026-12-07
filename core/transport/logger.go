package transport

import (
	"fmt"
	"strings"
	"sync"
	"time"

	xrayLog "github.com/xtls/xray-core/common/log"
	"github.com/xesterr76/vlessgram/core/config"
)

const maxLogEntries = 256

type ringLogHandler struct {
	mu      sync.Mutex
	entries []string
}

var diagLogger = &ringLogHandler{
	entries: make([]string, 0, maxLogEntries),
}

func initLogHandler() {
	xrayLog.RegisterHandler(diagLogger)
}

func (l *ringLogHandler) Handle(msg xrayLog.Message) {
	if msg == nil {
		return
	}
	l.Append(msg.String())
}

func (l *ringLogHandler) Append(line string) {
	redacted := config.RedactText(strings.TrimSpace(line))
	if redacted == "" {
		return
	}
	stamped := fmt.Sprintf("[%s] %s", time.Now().UTC().Format("15:04:05.000"), redacted)
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) >= maxLogEntries {
		copy(l.entries, l.entries[1:])
		l.entries[len(l.entries)-1] = stamped
		return
	}
	l.entries = append(l.entries, stamped)
}

func LogDiagnostic(format string, args ...any) {
	diagLogger.Append(fmt.Sprintf(format, args...))
}

func GetLogs() string {
	diagLogger.mu.Lock()
	defer diagLogger.mu.Unlock()
	return strings.Join(diagLogger.entries, "\n")
}
