package yaml

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"

	"ai-workflow-runner/internal/domain/entity"
	yamlv3 "gopkg.in/yaml.v3"
)

func Load(files fs.FS) (map[string]entity.Definition, error) {
	definitions := make(map[string]entity.Definition)
	for _, pattern := range []string{"*.yaml", "*.yml"} {
		paths, err := fs.Glob(files, pattern)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			definition, err := read(files, path)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			if _, exists := definitions[definition.ID]; exists {
				return nil, fmt.Errorf("duplicate workflow ID %q", definition.ID)
			}
			definitions[definition.ID] = definition
		}
	}
	return definitions, nil
}

func read(files fs.FS, path string) (entity.Definition, error) {
	var definition entity.Definition
	file, err := files.Open(path)
	if err != nil {
		return definition, err
	}
	defer file.Close()
	const limit = MaxBytes
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return definition, err
	}
	return Decode(data)
}

const MaxBytes = 1 << 20

func Decode(data []byte) (entity.Definition, error) {
	var definition entity.Definition
	if len(data) > MaxBytes {
		return definition, fmt.Errorf("workflow file exceeds 1 MiB")
	}
	decoder := yamlv3.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&definition); err != nil {
		return definition, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return definition, fmt.Errorf("workflow file must contain exactly one YAML document")
	}
	return definition, nil
}

func Encode(definition entity.Definition) ([]byte, error) {
	return yamlv3.Marshal(definition)
}
