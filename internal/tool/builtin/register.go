package builtin

import (
	"github.com/larsn03/axolcode/internal/tool"
)

// RegisterAll adds every built-in tool to the registry.
func RegisterAll(r *tool.Registry, st tool.SessionState) {
	be, cfg := r.Backend(), r.Cfg()
	r.Add(NewBash(be, cfg))
	r.Add(NewBashOutput())
	r.Add(NewReadFile(be))
	r.Add(NewWriteFile(be))
	r.Add(NewEditFile(be))
	r.Add(NewGlob(be))
	r.Add(NewGrep(be))
	r.Add(NewWebSearch(cfg))
	r.Add(NewWebFetch(cfg))
	r.Add(NewTodo(st))
	r.Add(NewAskUser(st))
	r.Add(NewSkill(cfg, st))
}
