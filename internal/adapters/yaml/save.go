package yaml

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

// Repository stores workflows as YAML files. Definitions in base (the bundled
// workflows or the -workflows directory) are read-only; created and edited
// definitions are written to dir and override base definitions with the same ID.
type Repository struct {
	base fs.FS
	dir  string
}

var _ ports.WorkflowRepository = (*Repository)(nil)

func NewRepository(base fs.FS, dir string) *Repository {
	return &Repository{base: base, dir: dir}
}

func (r *Repository) Load() (map[string]entity.Definition, error) {
	definitions, err := Load(r.base)
	if err != nil {
		return nil, err
	}
	edits, err := Load(os.DirFS(r.dir))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.dir, err)
	}
	for id, definition := range edits {
		definitions[id] = definition
	}
	return definitions, nil
}

// Save writes the definition atomically to <dir>/<id>.yaml.
func (r *Repository) Save(definition entity.Definition) error {
	data, err := Encode(definition)
	if err != nil {
		return err
	}
	if len(data) > MaxBytes {
		return fmt.Errorf("%w: workflow file exceeds 1 MiB", entity.ErrInvalid)
	}
	if err := os.MkdirAll(r.dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(r.dir, ".edit-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	// A file under another name may hold the same ID; drop it so the new one
	// is the only copy.
	path := filepath.Join(r.dir, definition.ID+".yaml")
	if old, err := r.editPath(definition.ID); err == nil && old != path {
		if err := os.Remove(old); err != nil {
			return err
		}
	}
	return os.Rename(file.Name(), path)
}

func (r *Repository) Delete(id string) error {
	bundled, err := Load(r.base)
	if err != nil {
		return err
	}
	if _, ok := bundled[id]; ok {
		return entity.ErrWorkflowReadOnly
	}
	path, err := r.editPath(id)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// editPath finds the file in dir that defines id. File names need not match IDs.
func (r *Repository) editPath(id string) (string, error) {
	files := os.DirFS(r.dir)
	for _, pattern := range []string{"*.yaml", "*.yml"} {
		paths, err := fs.Glob(files, pattern)
		if err != nil {
			return "", err
		}
		for _, path := range paths {
			definition, err := read(files, path)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				return "", fmt.Errorf("%s: %w", path, err)
			}
			if definition.ID == id {
				return filepath.Join(r.dir, path), nil
			}
		}
	}
	return "", entity.ErrWorkflowNotFound
}
