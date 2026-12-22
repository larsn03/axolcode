package backend

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
)

// Local executes everything on this machine.
type Local struct {
	projectDir string
}

// NewLocal builds a local backend rooted at dir.
func NewLocal(dir string) (*Local, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return &Local{projectDir: abs}, nil
}

func (l *Local) Host() string       { return "local" }
func (l *Local) Remote() bool       { return false }
func (l *Local) ProjectDir() string { return l.projectDir }
func (l *Local) Close() error       { return nil }

func (l *Local) shell() string {
	if p, err := exec.LookPath("bash"); err == nil {
		return p
	}
	return "/bin/sh"
}

func (l *Local) Run(ctx context.Context, dir, command string, timeout time.Duration) (Output, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if dir == "" {
		dir = l.projectDir
	}
	cmd := exec.CommandContext(cctx, l.shell(), "-c", command)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	var out Output
	out.Combined = buf.String()
	if cctx.Err() == context.DeadlineExceeded {
		out.TimedOut = true
		out.ExitCode = -1
		return out, nil
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			out.ExitCode = ee.ExitCode()
		} else {
			return out, err
		}
	}
	return out, nil
}

func (l *Local) ReadFile(ctx context.Context, path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (l *Local) WriteFile(ctx context.Context, path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".axol.tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	info, err := os.Stat(path)
	mode := fs.FileMode(0o644)
	if err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func (l *Local) Stat(ctx context.Context, path string) (fs.FileInfo, error) {
	return os.Stat(path)
}

func (l *Local) Exists(ctx context.Context, path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (l *Local) ListDir(ctx context.Context, path string) ([]fs.FileInfo, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	out := make([]fs.FileInfo, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, info)
	}
	return out, nil
}

func (l *Local) Remove(ctx context.Context, path string) error {
	return os.Remove(path)
}

func (l *Local) MkdirAll(ctx context.Context, path string) error {
	return os.MkdirAll(path, 0o755)
}

func (l *Local) Glob(ctx context.Context, dir, pattern string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	fsys := os.DirFS(dir)
	matches, err := doublestar.Glob(fsys, pattern)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range matches {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		default:
		}
		// skip directories
		if info, err := os.Stat(filepath.Join(dir, m)); err == nil && info.IsDir() {
			continue
		}
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (l *Local) Abs(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(l.projectDir, path))
}

// rel displays paths relative to the project dir where possible.
func Rel(projectDir, path string) string {
	if r, err := filepath.Rel(projectDir, path); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return path
}
