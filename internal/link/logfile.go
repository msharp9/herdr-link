package link

import (
	"os"
	"path/filepath"
	"sync"
)

// MaxLogBytes is the size at which a log started with [OpenLog] moves to path.old and a new one
// starts, so a log and the one before it take at most twice this much.
const MaxLogBytes = 10 << 20

// Log is an append-only log file that starts again when it grows past MaxLogBytes.
type Log struct {
	path string
	mu   sync.Mutex
	file *os.File
	size int64
}

// OpenLog opens the log at path for appending, creating its directory.
func OpenLog(path string) (*Log, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	log := &Log{path: path}
	if err := log.open(); err != nil {
		return nil, err
	}
	if log.size > MaxLogBytes {
		if err := log.rotate(); err != nil {
			_ = log.file.Close()
			return nil, err
		}
	}
	return log, nil
}

func (l *Log) open() error {
	file, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return err
	}
	l.file, l.size = file, info.Size()
	return nil
}

func (l *Log) rotate() error {
	if err := l.file.Close(); err != nil {
		return err
	}
	if err := os.Rename(l.path, l.path+".old"); err != nil {
		return err
	}
	return l.open()
}

// Write appends p, first starting a new log if p would take this one past MaxLogBytes.
func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size > 0 && l.size+int64(len(p)) > MaxLogBytes {
		if err := l.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := l.file.Write(p)
	l.size += int64(n)
	return n, err
}

// Close closes the log file.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.Close()
}
