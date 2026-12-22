package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kevinburke/ssh_config"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/term"
)

// Target describes a remote machine to connect to.
type Target struct {
	Host       string
	User       string
	Port       int
	Identity   string // optional explicit key path
	ProjectDir string // remote project root
}

// SSH executes commands and file operations on a remote host over a single
// persistent connection (ssh for commands, sftp for files).
type SSH struct {
	t Target

	mu      sync.Mutex
	cli     *ssh.Client
	sftp    *sftp.Client
	askPass func(prompt string) ([]byte, error)
}

var _ Backend = (*SSH)(nil)

// NewSSH connects to the target, resolving ~/.ssh/config when useConfig is
// set. Password prompts (if needed) happen immediately, before the TUI
// starts.
func NewSSH(t Target, useConfig bool) (*SSH, error) {
	if t.Port == 0 {
		t.Port = 22
	}
	s := &SSH{t: t}
	if t.Port == 0 {
		s.t.Port = 22
	}
	if useConfig {
		if h, err := resolveSSHConfig(t.Host); err == nil && h != nil {
			if h.HostName != "" {
				s.t.Host = h.HostName
			}
			if t.User == "" && h.User != "" {
				s.t.User = h.User
			}
			if t.Port == 22 && h.Port != "" {
				if p2, err := strconv.Atoi(h.Port); err == nil && p2 > 0 {
					s.t.Port = p2
				}
			}
			if t.Identity == "" && len(h.IdentityFiles) > 0 {
				s.t.Identity = h.IdentityFiles[0]
			}
		}
	}
	if s.t.User == "" {
		s.t.User = currentUser()
	}
	if s.t.ProjectDir == "" || s.t.ProjectDir == "~" {
		s.t.ProjectDir = "/home/" + s.t.User
	}
	if err := s.dial(); err != nil {
		return nil, err
	}
	// Verify the project dir exists to give an early, friendly error.
	if _, err := s.sftp.Stat(s.t.ProjectDir); err != nil {
		return nil, fmt.Errorf("remote directory %s not reachable on %s@%s: %w", s.t.ProjectDir, s.t.User, s.t.Host, err)
	}
	return s, nil
}

func currentUser() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return "root"
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
	}
	return os.ExpandEnv(p)
}

type sshCfgHost struct {
	HostName      string
	Port          string
	User          string
	IdentityFiles []string
}

func resolveSSHConfig(host string) (*sshCfgHost, error) {
	p := filepath.Join(os.Getenv("HOME"), ".ssh", "config")
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cfg, err := ssh_config.Decode(f)
	if err != nil {
		return nil, err
	}
	out := &sshCfgHost{}
	get := func(key string) string {
		v, err := cfg.Get(host, key)
		if err != nil {
			return ""
		}
		return v
	}
	out.HostName = get("hostname")
	out.Port = get("port")
	out.User = get("user")
	if ids, err := cfg.GetAll(host, "identityfile"); err == nil {
		for _, id := range ids {
			expanded := expandHome(id)
			if matches, _ := filepath.Glob(expanded); len(matches) > 0 && fileExists(matches[0]) {
				out.IdentityFiles = append(out.IdentityFiles, matches[0])
			}
		}
	}
	return out, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// dial establishes (or re-establishes) the connection.
func (s *SSH) dial() error {
	auths, err := s.authMethods(nil)
	if err != nil {
		return err
	}
	addr := fmt.Sprintf("%s:%d", s.t.Host, s.t.Port)
	conf := &ssh.ClientConfig{
		User:            s.t.User,
		Auth:            auths,
		HostKeyCallback: ssh.HostKeyCallback(hostKeyCallback),
		Timeout:         15 * time.Second,
	}
	cli, err := ssh.Dial("tcp", addr, conf)
	if err != nil && strings.Contains(err.Error(), "unable to authenticate") {
		pass, perr := s.promptPassword()
		if perr != nil {
			return fmt.Errorf("ssh auth failed for %s@%s: %w", s.t.User, s.t.Host, err)
		}
		auths, err = s.authMethods(pass)
		if err != nil {
			return err
		}
		conf.Auth = auths
		cli, err = ssh.Dial("tcp", addr, conf)
	}
	if err != nil {
		return fmt.Errorf("ssh dial %s@%s: %w", s.t.User, s.t.Host, err)
	}
	sf, err := sftp.NewClient(cli)
	if err != nil {
		cli.Close()
		return err
	}
	s.cli, s.sftp = cli, sf
	return nil
}

func hostKeyCallback(hostname string, remote net.Addr, key ssh.PublicKey) error {
	// v1: accept on first use and record in ~/.axolcode/known_hosts so
	// changes can be detected later.
	home, err := stateDir()
	if err != nil {
		return nil // can't track; accept
	}
	p := filepath.Join(home, "known_hosts")
	data, _ := os.ReadFile(p)
	line := hostname + " " + ssh.FingerprintSHA256(key)
	for _, l := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(l, hostname+" ") {
			if l != line {
				return fmt.Errorf("host key for %s changed! (expected %s, got %s) — remove the old line from %s if this is legitimate", hostname, l, line, p)
			}
			return nil
		}
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		fmt.Fprintf(f, "%s\n", line)
		f.Close()
	}
	return nil
}

func stateDir() (string, error) {
	if h := os.Getenv("AXOLCODE_HOME"); h != "" {
		return h, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".axolcode"), nil
}

func netDialUnix(sock string) (net.Conn, error) { return net.Dial("unix", sock) }

func readAllLimited(r io.Reader, max int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, max))
}

func (s *SSH) authMethods(password *string) ([]ssh.AuthMethod, error) {
	var out []ssh.AuthMethod
	// ssh-agent first
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := netDialUnix(sock); err == nil {
			if signerList, err := agent.NewClient(conn).Signers(); err == nil && len(signerList) > 0 {
				out = append(out, ssh.PublicKeys(signerList...))
			}
		}
	}
	// identity files
	var candidates []string
	if s.t.Identity != "" {
		candidates = append(candidates, expandHome(s.t.Identity))
	}
	if len(candidates) == 0 {
		h := os.Getenv("HOME")
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			if p := filepath.Join(h, ".ssh", name); fileExists(p) {
				candidates = append(candidates, p)
			}
		}
	}
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var signer ssh.Signer
		if password != nil {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(*password))
		} else {
			signer, err = ssh.ParsePrivateKey(data)
		}
		if err != nil {
			continue // passphrase-protected: handled via agent, password round, or skipped
		}
		out = append(out, ssh.PublicKeys(signer))
	}
	if password != nil {
		out = append(out, ssh.Password(*password))
	}
	if len(out) == 0 {
		if password == nil {
			return nil, errors.New("no usable ssh authentication found (no agent, no unprotected keys)")
		}
		out = append(out, ssh.Password(*password))
	}
	return out, nil
}

func (s *SSH) promptPassword() (*string, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fmt.Fprintf(os.Stderr, "ssh password for %s@%s: ", s.t.User, s.t.Host)
	b, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return nil, err
	}
	v := string(b)
	return &v, nil
}

// ensure returns live clients, reconnecting once if the connection dropped.
func (s *SSH) ensure() (*ssh.Client, *sftp.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cli != nil {
		if _, _, err := s.cli.SendRequest("keepalive@axolcode", true, nil); err == nil {
			return s.cli, s.sftp, nil
		}
		s.cli.Close()
		s.cli, s.sftp = nil, nil
	}
	if err := s.dial(); err != nil {
		return nil, nil, err
	}
	return s.cli, s.sftp, nil
}

func (s *SSH) Host() string       { return s.t.User + "@" + s.t.Host }
func (s *SSH) Remote() bool       { return true }
func (s *SSH) ProjectDir() string { return s.t.ProjectDir }

func (s *SSH) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sftp != nil {
		s.sftp.Close()
	}
	if s.cli != nil {
		return s.cli.Close()
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (s *SSH) Run(ctx context.Context, dir, command string, timeout time.Duration) (Output, error) {
	cli, _, err := s.ensure()
	if err != nil {
		return Output{}, err
	}
	if dir == "" {
		dir = s.t.ProjectDir
	}
	script := "cd " + shellQuote(dir) + " && " + command
	sess, err := cli.NewSession()
	if err != nil {
		// connection probably dead; retry once on next call
		return Output{}, fmt.Errorf("ssh session: %w", err)
	}
	defer sess.Close()
	var buf bytes.Buffer
	sess.Stdout = &buf
	sess.Stderr = &buf

	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	done := make(chan struct{})
	var out Output
	go func() {
		select {
		case <-cctx.Done():
			_ = sess.Signal(ssh.SIGKILL)
			_ = sess.Close()
		case <-done:
		}
	}()
	err = sess.Run("sh -c " + shellQuote(script))
	close(done)
	out.Combined = buf.String()
	if cctx.Err() == context.DeadlineExceeded {
		out.TimedOut = true
		out.ExitCode = -1
		return out, nil
	}
	if err != nil {
		var ee *ssh.ExitError
		if errors.As(err, &ee) {
			out.ExitCode = ee.ExitStatus()
		} else if errors.Is(err, io.EOF) {
			// killed after timeout above
			out.TimedOut = true
			out.ExitCode = -1
		} else {
			return out, fmt.Errorf("ssh run: %w", err)
		}
	}
	return out, nil
}

func (s *SSH) retryFileOp(fn func(*sftp.Client) error) error {
	for attempt := 0; attempt < 2; attempt++ {
		_, sf, err := s.ensure()
		if err != nil {
			return err
		}
		err = fn(sf)
		if err == nil || !isConnErr(err) {
			return err
		}
	}
	return errors.New("ssh connection lost")
}

func isConnErr(err error) bool {
	msg := err.Error()
	for _, s := range []string{"file already closed", "connection lost", "EOF", "broken pipe", "use of closed"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func (s *SSH) ReadFile(ctx context.Context, p string) ([]byte, error) {
	var data []byte
	err := s.retryFileOp(func(sf *sftp.Client) error {
		f, err := sf.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		data, err = readAllLimited(f, 10<<20)
		return err
	})
	return data, err
}

func (s *SSH) WriteFile(ctx context.Context, p string, data []byte) error {
	return s.retryFileOp(func(sf *sftp.Client) error {
		if err := sf.MkdirAll(path.Dir(p)); err != nil {
			return err
		}
		f, err := sf.Create(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.Write(data)
		return err
	})
}

func (s *SSH) Stat(ctx context.Context, p string) (fs.FileInfo, error) {
	var info fs.FileInfo
	err := s.retryFileOp(func(sf *sftp.Client) error {
		var err error
		info, err = sf.Stat(p)
		return err
	})
	return info, err
}

func (s *SSH) Exists(ctx context.Context, p string) bool {
	_, err := s.Stat(ctx, p)
	return err == nil
}

func (s *SSH) ListDir(ctx context.Context, p string) ([]fs.FileInfo, error) {
	var list []fs.FileInfo
	err := s.retryFileOp(func(sf *sftp.Client) error {
		var err error
		list, err = sf.ReadDir(p)
		return err
	})
	return list, err
}

func (s *SSH) Remove(ctx context.Context, p string) error {
	return s.retryFileOp(func(sf *sftp.Client) error { return sf.Remove(p) })
}

func (s *SSH) MkdirAll(ctx context.Context, p string) error {
	return s.retryFileOp(func(sf *sftp.Client) error { return sf.MkdirAll(p) })
}

func (s *SSH) Glob(ctx context.Context, dir, pattern string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	// The remote uses fnmatch where * matches across /; translate the
	// doublestar pattern accordingly.
	findPat := strings.ReplaceAll(pattern, "**", "*")
	if !strings.HasPrefix(findPat, "/") {
		findPat = "*/" + findPat
	}
	// Match against paths relative to dir plus dir prefix.
	cmd := fmt.Sprintf("find . -type f -path %s -print 2>/dev/null | head -n %d",
		shellQuote("./"+strings.TrimPrefix(findPat, "*/")), limit)
	if !strings.Contains(pattern, "/") {
		cmd = fmt.Sprintf("find . -type f -name %s -print 2>/dev/null | head -n %d", shellQuote(findPat), limit)
	}
	out, err := s.Run(ctx, dir, cmd, 60*time.Second)
	if err != nil {
		return nil, err
	}
	var res []string
	for _, l := range strings.Split(strings.TrimSpace(out.Combined), "\n") {
		if l == "" {
			continue
		}
		res = append(res, strings.TrimPrefix(l, "./"))
	}
	return res, nil
}

func (s *SSH) Abs(p string) string {
	if strings.HasPrefix(p, "~") {
		p = strings.Replace(p, "~", s.homeDir(), 1)
	}
	if strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	return path.Clean(s.t.ProjectDir + "/" + p)
}

func (s *SSH) homeDir() string { return "/home/" + s.t.User }
