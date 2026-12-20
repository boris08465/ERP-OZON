//go:build linux

package security

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Root is pinned to a directory descriptor. Kernel-assisted os.Root operations
// also enforce the boundary when a symlink is replaced concurrently.
type Root struct{ root *os.Root }

func OpenRoot(path string) (*Root, error) {
	r, e := os.OpenRoot(path)
	if e != nil {
		return nil, e
	}
	return &Root{r}, nil
}
func (r *Root) Close() error { return r.root.Close() }
func safeName(p string) bool {
	return p != "" && p != "." && !strings.ContainsRune(p, 0) && !strings.Contains(p, "\\") && !filepath.IsAbs(p) && filepath.IsLocal(p)
}
func (r *Root) Open(p string) (*os.File, error) {
	if !safeName(p) {
		return nil, errors.New("path_denied")
	}
	// Nonblocking open prevents a FIFO supplied as an artifact from hanging.
	f, e := r.root.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, errors.New("path_denied")
	}
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("not_regular")
	}
	return f, nil
}
func (r *Root) Read(p string, limit int) ([]byte, error) {
	f, e := r.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if e != nil {
		return nil, errors.New("read_error")
	}
	if len(b) > limit {
		return nil, errors.New("read_limit")
	}
	return b, nil
}

type limitedBuffer struct {
	mu       sync.Mutex
	data     bytes.Buffer
	Limit    int
	Exceeded bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if b.data.Len()+n > b.Limit {
		b.Exceeded = true
		return 0, errors.New("output_limit")
	}
	return b.data.Write(p)
}
func (b *limitedBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.data.String() }
func process(ctx context.Context, path string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, path, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error {
		if c.Process == nil {
			return nil
		}
		return syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
	c.WaitDelay = 200 * time.Millisecond
	return c
}

type Diagnostic struct {
	Tool string `json:"tool"`
	Path string `json:"path"`
}

func Diagnose(ctx context.Context, r *Root, d Diagnostic, timeout time.Duration, maxOutput int) (string, error) {
	if d.Tool != "file_bytes" || timeout <= 0 || maxOutput < 1 {
		return "", errors.New("diagnostic_denied")
	}
	f, e := r.Open(d.Path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || s.Size() > 1<<20 {
		return "", errors.New("read_limit")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := process(ctx, "/usr/bin/wc", "-c")
	c.Stdin = f
	c.Env = []string{"LANG=C", "PATH=/usr/bin:/bin"}
	b := &limitedBuffer{Limit: maxOutput}
	c.Stdout = b
	c.Stderr = b
	e = c.Run()
	if ctx.Err() != nil {
		return "", errors.New("diagnostic_timeout")
	}
	if b.Exceeded {
		return "", errors.New("output_limit")
	}
	if e != nil {
		return "", errors.New("diagnostic_error")
	}
	return strings.TrimSpace(b.String()), nil
}

// WriteJSON closes a blocked file/pipe writer on cancellation.
func WriteJSON(ctx context.Context, w io.WriteCloser, v any) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			w.Close()
		case <-done:
		}
	}()
	e := jsonEncode(w, v)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return e
}
