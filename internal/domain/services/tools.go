package services

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// WithLibrary lets agent steps use the user's skills and scripts, and checks
// that the ones a workflow names exist.
func WithLibrary(library ports.Library) RunOption {
	return func(s *RunService) { s.library = library }
}

// WithToolsDir sets where steps' skills and scripts are written for the
// CLIs; the default is a folder in the system temp directory.
func WithToolsDir(dir string) RunOption {
	return func(s *RunService) { s.toolsDir = dir }
}

// pluginName is the Claude plugin that carries a step's skills; Claude names
// them "runfoundry:<skill>".
const pluginName = "runfoundry"

// validateLibrary checks that the skills and scripts step names exist.
func (s *RunService) validateLibrary(step entity.Step) error {
	if len(step.Skills) == 0 && len(step.Scripts) == 0 {
		return nil
	}
	if step.IsGitHub() || step.IsJira() || step.IsSignal() || step.Uses != "" {
		return fmt.Errorf("step %q: only agent steps take skills and scripts", step.ID)
	}
	if s.library == nil {
		return fmt.Errorf("step %q: skills and scripts are not available", step.ID)
	}
	for _, name := range step.Skills {
		if _, err := s.library.Skill(name); err != nil {
			return fmt.Errorf("step %q: %w", step.ID, err)
		}
	}
	for _, name := range step.Scripts {
		if _, err := s.library.Script(name); err != nil {
			return fmt.Errorf("step %q: %w", step.ID, err)
		}
	}
	return nil
}

// prepareTools writes step's skills and scripts for the CLI into a folder
// of their own, outside the run folder so agents never commit them, and
// returns them with the text that tells the agent about them. The folder's
// path is the same on every attempt, so a resumed session still finds it.
func (s *RunService) prepareTools(runID string, step entity.Step) (ports.Tools, string, error) {
	var tools ports.Tools
	if len(step.Skills) == 0 && len(step.Scripts) == 0 {
		return tools, "", nil
	}
	if s.library == nil {
		return tools, "", fmt.Errorf("step %q uses skills or scripts, but no library is configured", step.ID)
	}
	root := s.toolsDir
	if root == "" {
		root = filepath.Join(os.TempDir(), "runfoundry-tools")
	}
	dir := filepath.Join(root, runID, step.ID)
	// Start clean so a skill or script removed from the step is gone.
	if err := os.RemoveAll(dir); err != nil {
		return tools, "", err
	}
	var text strings.Builder
	if len(step.Skills) > 0 {
		skills := make([]entity.Skill, 0, len(step.Skills))
		for _, name := range step.Skills {
			skill, err := s.library.Skill(name)
			if err != nil {
				return tools, "", fmt.Errorf("step %q: %w", step.ID, err)
			}
			skills = append(skills, skill)
		}
		if step.Provider == "claude" {
			plugin := filepath.Join(dir, "plugin")
			if err := writePlugin(plugin, skills); err != nil {
				return tools, "", err
			}
			tools.PluginDir = plugin
			text.WriteString("\n\n## Skills for this step\n\nFollow these skills, loaded for you as plugin skills. Invoke each one before you start:\n")
			for _, skill := range skills {
				fmt.Fprintf(&text, "- /%s:%s - %s\n", pluginName, skill.Name, skill.Description)
			}
		} else {
			text.WriteString("\n\n## Skills for this step\n\nFollow these instructions while you work.\n")
			for _, skill := range skills {
				fmt.Fprintf(&text, "\n### Skill: %s\n\n%s\n\n%s\n", skill.Name, skill.Description, strings.TrimSpace(skill.Content))
			}
		}
	}
	if len(step.Scripts) > 0 {
		scriptsDir := filepath.Join(dir, "scripts")
		if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
			return tools, "", err
		}
		text.WriteString("\n\n## Scripts you can run\n\nRun them from your working directory when they help:\n")
		for _, name := range step.Scripts {
			script, err := s.library.Script(name)
			if err != nil {
				return tools, "", fmt.Errorf("step %q: %w", step.ID, err)
			}
			content := script.Content
			if !strings.HasPrefix(content, "#!") {
				content = "#!/bin/sh\n" + content
			}
			path := filepath.Join(scriptsDir, name)
			if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
				return tools, "", err
			}
			fmt.Fprintf(&text, "- `%s` - %s\n", path, script.Description)
		}
		tools.ScriptsDir = scriptsDir
	}
	return tools, text.String(), nil
}

// writePlugin writes a Claude plugin holding skills, for claude --plugin-dir.
func writePlugin(dir string, skills []entity.Skill) error {
	if err := os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o755); err != nil {
		return err
	}
	manifest := fmt.Sprintf(`{"name": %q, "description": "Skills from the RunFoundry library", "version": "1.0.0"}`+"\n", pluginName)
	if err := os.WriteFile(filepath.Join(dir, ".claude-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
		return err
	}
	for _, skill := range skills {
		folder := filepath.Join(dir, "skills", skill.Name)
		if err := os.MkdirAll(folder, 0o755); err != nil {
			return err
		}
		content := fmt.Sprintf("---\nname: %s\ndescription: %q\n---\n\n%s\n", skill.Name, skill.Description, strings.TrimSpace(skill.Content))
		if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
