// Package logging provides an hourly-rollover, JSON-line file logger,
// matching the pattern used by the rendezvous server (www/lib/Logger.php).
package logging

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type Logger struct {
	dir      string
	name     string
	enabled  bool
	maxFiles int
}

// New creates a logger writing to dir. name identifies the running instance
// (config's mandatory Name field) and is embedded in the log filename so
// multiple instances (e.g. a sensor and a dashboard) sharing the same log
// directory don't write to the same file. If enabled is false, all log
// calls are no-ops.
func New(dir string, name string, enabled bool, maxFiles int) (*Logger, error) {
	if enabled {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create log dir %q: %w", dir, err)
		}
	}
	if maxFiles <= 0 {
		maxFiles = 5
	}
	return &Logger{dir: dir, name: name, enabled: enabled, maxFiles: maxFiles}, nil
}

func (l *Logger) Info(message string, fields map[string]any) {
	l.log("info", message, fields)
}

func (l *Logger) Warn(message string, fields map[string]any) {
	l.log("warn", message, fields)
}

func (l *Logger) Error(message string, fields map[string]any) {
	l.log("error", message, fields)
}

func (l *Logger) log(level, message string, fields map[string]any) {
	if !l.enabled {
		return
	}

	entry := map[string]any{
		"ts_ms":   time.Now().UnixMilli(),
		"level":   level,
		"message": message,
		"context": fields,
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}

	f, err := os.OpenFile(l.currentFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		f.Write(append(line, '\n'))
		f.Close()
	}

	l.trimOldFiles()
}

func (l *Logger) currentFile() string {
	return filepath.Join(l.dir, "beacon-"+l.name+"-"+time.Now().Format("2006-01-02-15")+".log")
}

func (l *Logger) trimOldFiles() {
	files, err := filepath.Glob(filepath.Join(l.dir, "beacon-"+l.name+"-*.log"))
	if err != nil || len(files) <= l.maxFiles {
		return
	}
	sort.Strings(files)
	for _, f := range files[:len(files)-l.maxFiles] {
		os.Remove(f)
	}
}
