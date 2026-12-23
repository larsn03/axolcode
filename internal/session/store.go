// Package session stores conversation transcripts as JSONL files under
// ~/.axolcode/sessions and lists them for the resume picker.
package session

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// Record is one JSONL line of a transcript.
type Record struct {
	Seq  int    `json:"seq"`
	TS   string `json:"ts"`
	Type string `json:"type"` // session | message | todos | title | meta

	Session *Header         `json:"session,omitempty"`
	Msg     *provider.Msg   `json:"msg,omitempty"`
	Todos   *[]tool.Todo    `json:"todos,omitempty"`
	Title   *string         `json:"title,omitempty"`
	Meta    *map[string]any `json:"meta,omitempty"`
}

// Header is the first record of a transcript.
type Header struct {
	ID        string    `json:"id"`
	Project   string    `json:"project"`
	Remote    string    `json:"remote,omitempty"` // user@host when the session targets SSH
	Model     string    `json:"model"`
	StartedAt time.Time `json:"started_at"`
}

// Summary describes a transcript for the picker.
type Summary struct {
	ID      string
	Title   string
	Project string
	Remote  string
	Model   string
	Updated time.Time
	Turns   int
	Size    int64
}

// Store appends records to one transcript.
type Store struct {
	path string
	seq  int
	f    *os.File
	bw   *bufio.Writer
}

// OpenStore opens (creating) the transcript for id.
func OpenStore(dir, id string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, id+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	// continue seq numbering if resuming an existing transcript
	seq := 0
	if recs, err := Load(path); err == nil && len(recs) > 0 {
		seq = recs[len(recs)-1].Seq
	}
	return &Store{path: path, seq: seq, f: f, bw: bufio.NewWriterSize(f, 1<<16)}, nil
}

func (s *Store) Path() string { return s.path }

// Append writes one record and flushes (crash-safety beats throughput here).
func (s *Store) Append(rec *Record) error {
	if s.f == nil {
		return nil
	}
	s.seq++
	rec.Seq = s.seq
	rec.TS = time.Now().Format(time.RFC3339Nano)
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if _, err := s.bw.Write(data); err != nil {
		return err
	}
	if err := s.bw.WriteByte('\n'); err != nil {
		return err
	}
	return s.bw.Flush()
}

// Message appends a conversation message.
func (s *Store) Message(m provider.Msg) error {
	return s.Append(&Record{Type: "message", Msg: &m})
}

// Close flushes and closes.
func (s *Store) Close() error {
	if s.f == nil {
		return nil
	}
	err := s.bw.Flush()
	if cerr := s.f.Close(); err == nil {
		err = cerr
	}
	s.f = nil
	return err
}

func Load(path string) ([]Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 32<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r Record
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			continue // tolerate corrupt lines
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// LoadTranscript loads a session by id from the sessions dir.
func LoadTranscript(dir, id string) ([]Record, error) {
	return Load(filepath.Join(dir, filepath.Base(id)+".jsonl"))
}

// List returns all transcripts newest-first.
func List(dir string) ([]Summary, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Summary
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		recs, err := Load(path)
		if err != nil || len(recs) == 0 {
			continue
		}
		info, _ := e.Info()
		sum := Summary{ID: strings.TrimSuffix(e.Name(), ".jsonl")}
		msgCount := 0
		if info != nil {
			sum.Size = info.Size()
			sum.Updated = info.ModTime()
		}
		for _, r := range recs {
			switch r.Type {
			case "session":
				if r.Session != nil {
					sum.Project = r.Session.Project
					sum.Remote = r.Session.Remote
					if sum.Updated.IsZero() {
						sum.Updated = r.Session.StartedAt
					}
				}
			case "title":
				if r.Title != nil {
					sum.Title = *r.Title
				}
			case "message":
				if r.Msg == nil {
					continue
				}
				msgCount++
				if r.Msg.Role == provider.RoleAssistant && strings.HasPrefix(r.Msg.Text, "✓") == false {
					sum.Turns++
				}
				if sum.Title == "" && r.Msg.Role == provider.RoleUser {
					t := strings.TrimSpace(r.Msg.Text)
					if i := strings.Index(t, "\n"); i > 0 {
						t = t[:i]
					}
					if len(t) > 60 {
						t = t[:57] + "…"
					}
					sum.Title = t
				}
			}
		}
		if msgCount == 0 {
			continue // empty transcript — a session that never spoke
		}
		out = append(out, sum)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, nil
}

// Delete removes one transcript.
func Delete(dir, id string) error {
	return os.Remove(filepath.Join(dir, filepath.Base(id)+".jsonl"))
}

// Prune deletes transcripts older than retentionDays (0 = keep everything).
func Prune(dir string, retentionDays int) (int, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	cut := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, nil
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cut) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err == nil {
			n++
		}
	}
	return n, nil
}

// NewID creates a sortable unique session id.
func NewID() string {
	return fmt.Sprintf("%s-%s", time.Now().Format("20060102-150405"), randHex(3))
}

func randHex(n int) string {
	b := make([]byte, n)
	if f, err := os.Open("/dev/urandom"); err == nil {
		f.Read(b)
		f.Close()
	}
	return fmt.Sprintf("%x", b)
}
