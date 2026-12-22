package builtin

import (
	"context"
	"fmt"

	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/skill"
	"github.com/larsn03/axolcode/internal/tool"
)

// Skill loads a SKILL.md bundle into the conversation on the model's own
// initiative (the user invokes skills via /skill:<name>).
type Skill struct {
	cfg *config.Config
	st  tool.SessionState
}

func NewSkill(cfg *config.Config, st tool.SessionState) *Skill {
	return &Skill{cfg: cfg, st: st}
}

func (t *Skill) Name() string { return "skill" }

func (t *Skill) Def() provider.ToolSchema {
	var names []string
	for _, s := range skill.Discovered(t.st.ProjectDir(), t.cfg.Skills.Paths) {
		names = append(names, s.Name+" — "+s.Description)
	}
	desc := "Load a skill's SKILL.md instructions when the task matches it."
	if len(names) > 0 {
		desc += " Available: " + joinLimited(names, 12)
	}
	return provider.ToolSchema{
		Name:        "skill",
		Description: desc,
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Skill name (exact)"},
			},
			"required": []string{"name"},
		},
	}
}

func (t *Skill) Preview(req *tool.Request) string {
	return tool.FirstLine(tool.GetString(req.Input, "name"), 60)
}
func (t *Skill) Mutating() bool                { return false }
func (t *Skill) FilePath(*tool.Request) string { return "" }

func (t *Skill) Execute(ctx context.Context, req *tool.Request) tool.Result {
	name := tool.GetString(req.Input, "name")
	if name == "" {
		return tool.ErrResult("name is required")
	}
	body, err := skill.Load(t.st.ProjectDir(), t.cfg.Skills.Paths, name)
	if err != nil {
		return tool.ErrResult("%v", err)
	}
	return tool.Result{Data: body}
}

func joinLimited(items []string, max int) string {
	out := ""
	for i, it := range items {
		if i >= max {
			out += fmt.Sprintf(" (+%d more)", len(items)-max)
			break
		}
		if i > 0 {
			out += "; "
		}
		out += it
	}
	return out
}
