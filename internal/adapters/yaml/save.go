package yaml

import (
	"fmt"
	"os"
	"path/filepath"

	"ai-workflow-runner/internal/domain/entity"
	yamlv3 "gopkg.in/yaml.v3"
)

func Save(directory string, definition entity.Definition) error {
	data, err := yamlv3.Marshal(definition)
	if err != nil {
		return err
	}
	if len(data) > 1<<20 {
		return fmt.Errorf("workflow file exceeds 1 MiB")
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}

	file, err := os.CreateTemp(directory, ".workflow-*")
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
	// Publish the complete file without replacing an existing definition.
	return os.Link(file.Name(), filepath.Join(directory, definition.ID+".yaml"))
}
