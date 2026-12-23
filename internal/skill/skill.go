// Package skill discovers and loads SKILL.md bundles from project and
// global skill directories.
package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/larsn03/axolcode/internal/config"
)

// Skill is one discovered skill.
type Skill struct {
	Name        string
	Description string
	Dir         string // directory containing SKILL.md
	Path        string // SKILL.md path
}

// Discovered returns all skills, project-local first, deduplicated by name.
func Discovered(projectDir string, searchPaths []string) []Skill {
	var seen = map[string]bool{}
	var out []Skill
	for _, sp := range searchPaths {
		root := config.ExpandHome(sp)
		if !filepath.IsAbs(root) {
			root = filepath.Join(projectDir, root)
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			path := filepath.Join(root, e.Name(), "SKILL.md")
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			s := parse(e.Name(), filepath.Join(root, e.Name()), path, data)
			if seen[s.Name] {
				continue
			}
			seen[s.Name] = true
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func parse(dirName, dir, path string, data []byte) Skill {
	s := Skill{Name: dirName, Dir: dir, Path: path}
	text := string(data)
	if strings.HasPrefix(text, "---") {
		if end := strings.Index(text[3:], "\n---"); end >= 0 {
			var fm struct {
				Name        string `yaml:"name"`
				Description string `yaml:"description"`
			}
			if yaml.Unmarshal([]byte(text[3:end+3]), &fm) == nil {
				if fm.Name != "" {
					s.Name = fm.Name
				}
				s.Description = strings.TrimSpace(fm.Description)
			}
		}
	}
	if s.Description == "" {
		// fall back to the first heading or line
		for _, l := range strings.Split(text, "\n") {
			l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "#"))
			if l != "" {
				s.Description = l
				break
			}
		}
	}
	if len(s.Description) > 200 {
		s.Description = s.Description[:200]
	}
	return s
}

// Load returns the full SKILL.md content for a skill name.
func Load(projectDir string, searchPaths []string, name string) (string, error) {
	for _, s := range Discovered(projectDir, searchPaths) {
		if s.Name == name {
			data, err := os.ReadFile(s.Path)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("<skill name=%q dir=%s>\n%s\n</skill>\n(The skill's supporting files live under %s — read or run them with your tools as the instructions direct.)", s.Name, s.Dir, string(data), s.Dir), nil
		}
	}
	return "", fmt.Errorf("skill %q not found (looked in: %s)", name, strings.Join(searchPaths, ", "))
}
