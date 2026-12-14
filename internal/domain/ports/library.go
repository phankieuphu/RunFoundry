package ports

import (
	"context"

	"runfoundry/internal/domain/entity"
)

// Library stores the user's skills and scripts. Get returns
// entity.ErrNotFound for a name it does not have.
type Library interface {
	Skills() ([]entity.Skill, error)
	Skill(name string) (entity.Skill, error)
	SaveSkill(skill entity.Skill) error
	DeleteSkill(name string) error

	Scripts() ([]entity.Script, error)
	Script(name string) (entity.Script, error)
	SaveScript(script entity.Script) error
	DeleteScript(name string) error
}

// Tools is what an agent step gets from the library, prepared on disk.
type Tools struct {
	// PluginDir is a Claude plugin folder holding the step's skills, or
	// empty when the step has none.
	PluginDir string
	// ScriptsDir holds the step's scripts, executable, or is empty.
	ScriptsDir string
}

type toolsKey struct{}

// WithTools returns ctx carrying the step's prepared skills and scripts.
func WithTools(ctx context.Context, tools Tools) context.Context {
	return context.WithValue(ctx, toolsKey{}, tools)
}

// ToolsOf returns the tools ctx carries, if any.
func ToolsOf(ctx context.Context) Tools {
	tools, _ := ctx.Value(toolsKey{}).(Tools)
	return tools
}
