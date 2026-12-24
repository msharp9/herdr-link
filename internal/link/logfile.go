package link

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// MaxLogBytes is the size at which [OpenLog] starts a new log, keeping one previous log beside it.
const MaxLogBytes = 10 << 20

// OpenLog opens the log file at path for appending, creating its directory. A log that has grown
// past MaxLogBytes is first renamed to path.old, replacing any older one.
func OpenLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	switch {
	case err == nil && info.Size() > MaxLogBytes:
		if err := os.Rename(path, path+".old"); err != nil {
			return nil, err
		}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
}
