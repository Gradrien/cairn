package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// store keeps one file per job, one event per line. A line is on disk
// (fsync) before the runtime acts on it. One process owns the folder.
type store struct {
	dir  string
	lock *os.File
}

// ErrLocked: another runtime owns the folder.
var ErrLocked = errors.New("another cairn runtime uses this folder")

func openStore(dir string) (*store, error) {
	// Jobs carry what clients shared: only their owner reads them.
	if err := os.MkdirAll(filepath.Join(dir, "jobs"), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "runtime.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, ErrLocked
	}
	return &store{dir: filepath.Join(dir, "jobs"), lock: f}, nil
}

func (s *store) close() { s.lock.Close() }

func (s *store) path(id string) string { return filepath.Join(s.dir, id+".jsonl") }

// append writes one event. On failure the file is put back as it was, so
// that a half-written line never ends up in the middle of a log.
func (s *store) append(id string, e Event) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.path(id), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if _, err = f.Write(append(line, '\n')); err == nil {
		err = f.Sync()
	}
	if err == nil && fi.Size() == 0 {
		err = syncDir(s.dir) // the file's name must survive too
	}
	if err != nil {
		_ = f.Truncate(fi.Size())
		return fmt.Errorf("job %s: %w", id, err)
	}
	return nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// ids lists the jobs on disk, oldest name first.
func (s *store) ids() ([]string, error) {
	es, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if id, ok := strings.CutSuffix(e.Name(), ".jsonl"); ok {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out, nil
}

// read returns a job's events. With repair, a last line cut by a crash is
// removed: it was never acknowledged. Anything else unreadable is an error.
func (s *store) read(id string, repair bool) ([]Event, error) {
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		return nil, err
	}
	if end := bytes.LastIndexByte(data, '\n') + 1; end < len(data) {
		if repair {
			if err := os.Truncate(s.path(id), int64(end)); err != nil {
				return nil, err
			}
		}
		data = data[:end]
	}
	var out []Event
	for i, l := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
		if len(data) == 0 {
			break
		}
		var e Event
		if err := json.Unmarshal(l, &e); err != nil {
			return nil, fmt.Errorf("job %s, line %d: %w", id, i+1, err)
		}
		out = append(out, e)
	}
	return out, nil
}
