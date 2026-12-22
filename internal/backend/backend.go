// Package backend abstracts "where files live and commands run". The agent
// always talks to a Backend; the local one runs on this machine, the SSH one
// on a remote host — the agent loop and tools never know the difference.
package backend

import (
	"context"
	"io/fs"
	"time"
)

// Output is the result of one command execution.
type Output struct {
	Combined string
	ExitCode int
	TimedOut bool
}

// Backend executes commands and file operations.
type Backend interface {
	// Host returns a display label: "local" or "user@host".
	Host() string
	Remote() bool
	// ProjectDir is the session's working root on this backend.
	ProjectDir() string

	Run(ctx context.Context, dir, command string, timeout time.Duration) (Output, error)

	ReadFile(ctx context.Context, path string) ([]byte, error)
	WriteFile(ctx context.Context, path string, data []byte) error
	Stat(ctx context.Context, path string) (fs.FileInfo, error)
	Exists(ctx context.Context, path string) bool
	ListDir(ctx context.Context, path string) ([]fs.FileInfo, error)
	Remove(ctx context.Context, path string) error
	MkdirAll(ctx context.Context, path string) error

	// Glob returns file matches for a doublestar pattern below dir.
	Glob(ctx context.Context, dir, pattern string, limit int) ([]string, error)

	// Abs resolves a possibly-relative path against the project dir.
	Abs(path string) string

	Close() error
}
