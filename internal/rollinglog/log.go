package rollinglog

import (
	"io"
	"os"
	"sync"
)

type Writer struct {
	mu    sync.Mutex
	path  string
	file  *os.File
	size  int64
	limit int64
}

func Open(path string, limit int64) (*Writer, error) {
	f, e := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	info, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, e
	}
	return &Writer{path: path, file: f, size: info.Size(), limit: limit}, nil
}
func (w *Writer) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.size > 0 && w.size+int64(len(b)) > w.limit {
		if e := w.file.Close(); e != nil {
			return 0, e
		}
		if e := os.Remove(w.path + ".1"); e != nil && !os.IsNotExist(e) {
			return 0, e
		}
		if e := os.Rename(w.path, w.path+".1"); e != nil {
			return 0, e
		}
		f, e := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY, 0600)
		if e != nil {
			return 0, e
		}
		w.file = f
		w.size = 0
	}
	n, e := w.file.Write(b)
	w.size += int64(n)
	if e == nil && n != len(b) {
		e = io.ErrShortWrite
	}
	return n, e
}
func (w *Writer) Close() error { w.mu.Lock(); defer w.mu.Unlock(); return w.file.Close() }
