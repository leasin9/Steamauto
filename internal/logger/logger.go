package logger

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Level int

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

func ParseLevel(s string) Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return LevelDebug
	case "warn", "warning":
		return LevelWarn
	case "error":
		return LevelError
	default:
		return LevelInfo
	}
}

func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "DEBUG"
	case LevelInfo:
		return "INFO"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	default:
		return "INFO"
	}
}

type Entry struct {
	ID         uint64 `json:"id"`
	Time       string `json:"time"`
	Level      string `json:"level"`
	Module     string `json:"module,omitempty"`
	Message    string `json:"message"`
	Status     string `json:"status,omitempty"` // "", "running", "ok", "warn", "error"
	Result     string `json:"result,omitempty"`
	ResultTime string `json:"result_time,omitempty"`
}

type Logger struct {
	mu       sync.RWMutex
	level    Level
	entries  []Entry
	maxSize  int
	nextID   uint64
	out      io.Writer
	file     *os.File
	fileDate string
	logDir   string
}

var defaultLogger = New(1000, "")

func Default() *Logger {
	return defaultLogger
}

func New(maxEntries int, logDir string) *Logger {
	if maxEntries <= 0 {
		maxEntries = 1000
	}
	return &Logger{
		level:   LevelInfo,
		entries: make([]Entry, 0, maxEntries),
		maxSize: maxEntries,
		out:     os.Stdout,
		logDir:  logDir,
	}
}

func (l *Logger) Configure(logDir string, levelStr string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.logDir = logDir
	l.level = ParseLevel(levelStr)
	if logDir != "" {
		_ = os.MkdirAll(logDir, 0o700)
	}
}

func (l *Logger) SetLevel(levelStr string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.level = ParseLevel(levelStr)
}

func (l *Logger) rotateLocked(now time.Time) {
	if l.logDir == "" {
		return
	}
	dateStr := now.Format("2006-01-02")
	if l.file != nil && l.fileDate == dateStr {
		return
	}
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	if err := os.MkdirAll(l.logDir, 0o700); err != nil {
		return
	}
	path := filepath.Join(l.logDir, fmt.Sprintf("steamauto-%s.log", dateStr))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	l.file = f
	l.fileDate = dateStr
}

func (l *Logger) appendLocked(entry Entry) {
	if len(l.entries) >= l.maxSize {
		copy(l.entries, l.entries[1:])
		l.entries[len(l.entries)-1] = entry
	} else {
		l.entries = append(l.entries, entry)
	}
}

func (l *Logger) writeLineLocked(now time.Time, line string) {
	_, _ = io.WriteString(l.out, line)
	l.rotateLocked(now)
	if l.file != nil {
		_, _ = io.WriteString(l.file, line)
	}
}

// Begin starts a paired operation log entry (start + result grouped together).
func (l *Logger) Begin(module, format string, args ...any) uint64 {
	msg := format
	if len(args) > 0 {
		msg = fmt.Sprintf(format, args...)
	}
	now := time.Now()
	ts := now.Format("15:04:05")

	l.mu.Lock()
	defer l.mu.Unlock()
	l.nextID++
	entry := Entry{
		ID:      l.nextID,
		Time:    ts,
		Level:   LevelInfo.String(),
		Module:  module,
		Message: msg,
		Status:  "running",
	}
	l.appendLocked(entry)
	l.writeLineLocked(now, fmt.Sprintf("%s  %s\n", ts, msg))
	return entry.ID
}

// End completes a previously started operation log entry, attaching its result to the same item.
func (l *Logger) End(id uint64, level Level, format string, args ...any) {
	res := format
	if len(args) > 0 {
		res = fmt.Sprintf(format, args...)
	}
	now := time.Now()
	ts := now.Format("15:04:05")
	status := "ok"
	switch level {
	case LevelWarn:
		status = "warn"
	case LevelError:
		status = "error"
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.entries) - 1; i >= 0; i-- {
		if l.entries[i].ID == id {
			l.entries[i].Level = level.String()
			l.entries[i].Status = status
			l.entries[i].Result = res
			l.entries[i].ResultTime = ts
			break
		}
	}
	l.writeLineLocked(now, fmt.Sprintf("%s  ↳ %s\n", ts, res))
}

func (l *Logger) Log(level Level, module, format string, args ...any) {
	msg := format
	if len(args) > 0 {
		msg = fmt.Sprintf(format, args...)
	}
	now := time.Now()
	ts := now.Format("15:04:05")

	l.mu.Lock()
	if level < l.level {
		l.mu.Unlock()
		return
	}
	l.nextID++
	status := ""
	switch level {
	case LevelWarn:
		status = "warn"
	case LevelError:
		status = "error"
	}
	entry := Entry{
		ID:      l.nextID,
		Time:    ts,
		Level:   level.String(),
		Module:  module,
		Message: msg,
		Status:  status,
	}
	l.appendLocked(entry)
	l.writeLineLocked(now, fmt.Sprintf("%s  %s\n", ts, msg))
	l.mu.Unlock()
}

func (l *Logger) Debug(module, format string, args ...any) {
	l.Log(LevelDebug, module, format, args...)
}

func (l *Logger) Info(module, format string, args ...any) {
	l.Log(LevelInfo, module, format, args...)
}

func (l *Logger) Warn(module, format string, args ...any) {
	l.Log(LevelWarn, module, format, args...)
}

func (l *Logger) Error(module, format string, args ...any) {
	l.Log(LevelError, module, format, args...)
}

func (l *Logger) Recent(limit int, levelFilter string) []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if limit <= 0 || limit > len(l.entries) {
		limit = len(l.entries)
	}
	filter := strings.ToUpper(strings.TrimSpace(levelFilter))
	res := make([]Entry, 0, limit)
	for i := len(l.entries) - 1; i >= 0 && len(res) < limit; i-- {
		e := l.entries[i]
		if filter != "" && filter != "ALL" && e.Level != filter {
			continue
		}
		res = append(res, e)
	}
	return res
}

func (l *Logger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}
