package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/larsn03/axolcode/internal/agentcore"
	"github.com/larsn03/axolcode/internal/backend"
	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/session"
)

// SessionsDir is the transcript directory for this install.
func SessionsDir() string {
	if h := os.Getenv("AXOLCODE_HOME"); h != "" {
		return filepath.Join(h, "sessions")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".axolcode", "sessions")
}

// NewSession builds a fresh local session rooted at dir.
func NewSession(cfg *config.Config, dir string) (*agentcore.Session, error) {
	p, spec, err := cfg.LookupModel(cfg.Model)
	if err != nil {
		return nil, err
	}
	be, err := backend.NewLocal(dir)
	if err != nil {
		return nil, err
	}
	return openSession(cfg, be, p, spec, session.NewID())
}

// NewSessionOn builds a fresh transcript on an existing backend (/new).
func NewSessionOn(cfg *config.Config, be backend.Backend) (*agentcore.Session, error) {
	p, spec, err := cfg.LookupModel(cfg.Model)
	if err != nil {
		return nil, err
	}
	return openSession(cfg, be, p, spec, session.NewID())
}

// NewSSHSession builds a session that acts on a remote project over SSH.
// target is "alias|user@host"; project is the remote directory ("" → home).
func NewSSHSession(cfg *config.Config, target, project string) (*agentcore.Session, error) {
	p, spec, err := cfg.LookupModel(cfg.Model)
	if err != nil {
		return nil, err
	}
	t := backend.Target{ProjectDir: project}
	host := target
	if named, ok := cfg.SSH.Hosts[target]; ok {
		host = named.Host
		t.User, t.Port, t.Identity = named.User, named.Port, named.Identity
		if t.ProjectDir == "" {
			t.ProjectDir = named.ProjectDir
		}
	}
	if at := strings.LastIndex(host, "@"); at > 0 {
		t.User, t.Host = host[:at], host[at+1:]
	} else {
		t.Host = host
	}
	be, err := backend.NewSSH(t, cfg.SSH.UseSSHConfig)
	if err != nil {
		return nil, err
	}
	return openSession(cfg, be, p, spec, session.NewID())
}

func openSession(cfg *config.Config, be backend.Backend, p *config.Provider, spec *config.ModelSpec, id string) (*agentcore.Session, error) {
	store, err := session.OpenStore(SessionsDir(), id)
	if err != nil {
		return nil, err
	}
	sess, err := agentcore.New(cfg, be, store, agentcore.NewProvider(p), p.Name, spec.ID, spec)
	if err != nil {
		store.Close()
		return nil, err
	}
	sess.ID = id
	return sess, nil
}

// ResumeSession reopens a transcript: backend is rebuilt (SSH dial may take
// a moment), messages and todos are replayed. Returns (sess, errText).
func ResumeSession(cfg *config.Config, dir string, sum session.Summary) (*agentcore.Session, string) {
	recs, err := session.LoadTranscript(dir, sum.ID)
	if err != nil {
		return nil, "cannot read transcript: " + err.Error()
	}
	modelRef := cfg.Model
	for _, r := range recs {
		if r.Meta != nil {
			if m, ok := (*r.Meta)["model"].(string); ok && m != "" {
				modelRef = m
			}
		}
	}
	p, spec, err := cfg.LookupModel(modelRef)
	if err != nil {
		return nil, err.Error()
	}

	var be backend.Backend
	if sum.Remote != "" {
		at := strings.LastIndex(sum.Remote, "@")
		t := backend.Target{User: sum.Remote[:at], Host: sum.Remote[at+1:], ProjectDir: sum.Project}
		named, err := backend.NewSSH(t, cfg.SSH.UseSSHConfig)
		if err != nil {
			return nil, fmt.Sprintf("ssh reconnect failed: %v", err)
		}
		be = named
	} else {
		dir := sum.Project
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			cwd, _ := os.Getwd()
			dir = cwd
		}
		be, err = backend.NewLocal(dir)
		if err != nil {
			return nil, err.Error()
		}
	}

	store, err := session.OpenStore(dir, sum.ID)
	if err != nil {
		return nil, err.Error()
	}
	sess, err := agentcore.New(cfg, be, store, agentcore.NewProvider(p), p.Name, spec.ID, spec)
	if err != nil {
		store.Close()
		return nil, err.Error()
	}
	sess.ID = sum.ID
	sess.Replay(recs)
	return sess, ""
}
