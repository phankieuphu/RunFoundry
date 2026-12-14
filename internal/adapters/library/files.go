// Package library stores the user's skills and scripts as plain files, so
// they are easy to read, back up and keep in git:
//
//	<dir>/skills/<name>/SKILL.md   Claude's skill format: front matter with
//	                               name and description, then Markdown
//	<dir>/scripts/<name>.yaml      description and content
//
// A skill folder copied from ~/.claude/skills works as is.
package library

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"runfoundry/internal/domain/entity"
)

type Files struct {
	dir string
	mu  sync.Mutex
}

// New returns a library in dir, which is created when something is saved.
func New(dir string) *Files { return &Files{dir: dir} }

func (f *Files) skillPath(name string) string {
	return filepath.Join(f.dir, "skills", name, "SKILL.md")
}

func (f *Files) scriptPath(name string) string {
	return filepath.Join(f.dir, "scripts", name+".yaml")
}

func (f *Files) Skills() ([]entity.Skill, error) {
	entries, err := os.ReadDir(filepath.Join(f.dir, "skills"))
	if errors.Is(err, fs.ErrNotExist) {
		return []entity.Skill{}, nil
	}
	if err != nil {
		return nil, err
	}
	skills := []entity.Skill{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skill, err := f.Skill(entry.Name())
		if errors.Is(err, entity.ErrLibraryNotFound) {
			continue // a folder without SKILL.md
		}
		if err != nil {
			return nil, err
		}
		skills = append(skills, skill)
	}
	return skills, nil
}

func (f *Files) Skill(name string) (entity.Skill, error) {
	if err := checkName("skill", name); err != nil {
		return entity.Skill{}, err
	}
	data, err := os.ReadFile(f.skillPath(name))
	if errors.Is(err, fs.ErrNotExist) {
		return entity.Skill{}, fmt.Errorf("%w: skill %q", entity.ErrLibraryNotFound, name)
	}
	if err != nil {
		return entity.Skill{}, err
	}
	meta, body := splitFrontMatter(string(data))
	return entity.Skill{Name: name, Description: meta.Description, Content: body}, nil
}

func (f *Files) SaveSkill(skill entity.Skill) error {
	if err := skill.Validate(); err != nil {
		return err
	}
	front, err := yaml.Marshal(frontMatter{Name: skill.Name, Description: skill.Description})
	if err != nil {
		return err
	}
	content := "---\n" + string(front) + "---\n\n" + strings.TrimLeft(skill.Content, "\n")
	f.mu.Lock()
	defer f.mu.Unlock()
	return writeAtomic(f.skillPath(skill.Name), []byte(content))
}

func (f *Files) DeleteSkill(name string) error {
	if _, err := f.Skill(name); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return os.RemoveAll(filepath.Dir(f.skillPath(name)))
}

type scriptFile struct {
	Description string `yaml:"description"`
	Content     string `yaml:"content"`
}

func (f *Files) Scripts() ([]entity.Script, error) {
	entries, err := os.ReadDir(filepath.Join(f.dir, "scripts"))
	if errors.Is(err, fs.ErrNotExist) {
		return []entity.Script{}, nil
	}
	if err != nil {
		return nil, err
	}
	scripts := []entity.Script{}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".yaml")
		if entry.IsDir() || !ok {
			continue
		}
		script, err := f.Script(name)
		if err != nil {
			return nil, err
		}
		scripts = append(scripts, script)
	}
	return scripts, nil
}

func (f *Files) Script(name string) (entity.Script, error) {
	if err := checkName("script", name); err != nil {
		return entity.Script{}, err
	}
	data, err := os.ReadFile(f.scriptPath(name))
	if errors.Is(err, fs.ErrNotExist) {
		return entity.Script{}, fmt.Errorf("%w: script %q", entity.ErrLibraryNotFound, name)
	}
	if err != nil {
		return entity.Script{}, err
	}
	var file scriptFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return entity.Script{}, fmt.Errorf("script %q: %w", name, err)
	}
	return entity.Script{Name: name, Description: file.Description, Content: file.Content}, nil
}

func (f *Files) SaveScript(script entity.Script) error {
	if err := script.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(scriptFile{Description: script.Description, Content: script.Content})
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return writeAtomic(f.scriptPath(script.Name), data)
}

func (f *Files) DeleteScript(name string) error {
	if _, err := f.Script(name); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return os.Remove(f.scriptPath(name))
}

// checkName refuses names that are not library names, so a path such as
// "../x" never reaches the file system.
func checkName(kind, name string) error {
	return entity.ValidateLibraryItem(kind, name, "-", "-")
}

type frontMatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// splitFrontMatter separates a SKILL.md's "---" front matter from its body.
func splitFrontMatter(text string) (frontMatter, string) {
	var meta frontMatter
	rest, ok := strings.CutPrefix(strings.ReplaceAll(text, "\r\n", "\n"), "---\n")
	if !ok {
		return meta, text
	}
	front, body, ok := strings.Cut(rest, "\n---")
	if !ok {
		return meta, text
	}
	_ = yaml.Unmarshal([]byte(front), &meta)
	body = strings.TrimPrefix(body, "\n")
	return meta, strings.TrimLeft(body, "\n")
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".save-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
