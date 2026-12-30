package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	quiet     bool
	logMu     sync.Mutex
	logWriter *os.File
)

func setupLogging(quietFlag bool) {
	quiet = quietFlag
	dir := filepath.Join(executableDir(), "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	file := filepath.Join(dir, fmt.Sprintf("checkin-%s.log", time.Now().Format("200601")))
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		logWriter = f
		cleanupOldLogs(dir, 90)
	}
}

func cleanupOldLogs(dir string, keepDays int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -keepDays)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "checkin-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func logLine(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	line := fmt.Sprintf("%s %s %s\n", time.Now().Format("2006-01-02 15:04:05,000"), level, msg)
	logMu.Lock()
	defer logMu.Unlock()
	if logWriter != nil {
		_, _ = logWriter.WriteString(line)
	}
	if !quiet {
		fmt.Print(line)
	}
}

func logInfo(format string, args ...any) {
	if quiet {
		return
	}
	logLine("INFO", format, args...)
}

func logWarn(format string, args ...any) {
	logLine("WARNING", format, args...)
}

func logError(format string, args ...any) {
	logLine("ERROR", format, args...)
}
