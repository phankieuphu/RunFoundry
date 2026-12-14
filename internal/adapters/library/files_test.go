package library

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"runfoundry/internal/domain/entity"
)

func TestSkillsRoundTripInClaudeFormat(t *testing.T) {
	dir := t.TempDir()
	lib := New(dir)
	if skills, err := lib.Skills(); err != nil || len(skills) != 0 {
		t.Fatalf("empty library: %v %v", skills, err)
	}
	skill := entity.Skill{Name: "go-style", Description: "Go conventions: errors, naming", Content: "# Go style\n\nWrap errors.\n"}
	if err := lib.SaveSkill(skill); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "skills", "go-style", "SKILL.md"))
	if err != nil || !strings.HasPrefix(string(data), "---\nname: go-style\ndescription: 'Go conventions: errors, naming'\n---\n\n# Go style") {
		t.Fatalf("SKILL.md = %q, %v", data, err)
	}
	got, err := lib.Skill("go-style")
	if err != nil || got != skill {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := lib.DeleteSkill("go-style"); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Skill("go-style"); !errors.Is(err, entity.ErrLibraryNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestSkillCopiedFromClaudeIsRead(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "skills", "review")
	os.MkdirAll(folder, 0o755)
	os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte("---\nname: review\ndescription: Review checklist\n---\nCheck tests.\n"), 0o644)
	skills, err := New(dir).Skills()
	if err != nil || len(skills) != 1 || skills[0].Description != "Review checklist" || skills[0].Content != "Check tests.\n" {
		t.Fatalf("%+v %v", skills, err)
	}
}

func TestScriptsRoundTripAndValidation(t *testing.T) {
	lib := New(t.TempDir())
	script := entity.Script{Name: "run-tests", Description: "Run the unit tests", Content: "#!/bin/sh\ngo test ./...\n"}
	if err := lib.SaveScript(script); err != nil {
		t.Fatal(err)
	}
	scripts, err := lib.Scripts()
	if err != nil || len(scripts) != 1 || scripts[0] != script {
		t.Fatalf("%+v %v", scripts, err)
	}
	for _, bad := range []entity.Script{
		{Name: "../escape", Description: "x", Content: "x"},
		{Name: "Upper", Description: "x", Content: "x"},
		{Name: "ok", Description: "", Content: "x"},
		{Name: "ok", Description: "two\nlines", Content: "x"},
		{Name: "ok", Description: "x", Content: "  "},
	} {
		if err := lib.SaveScript(bad); !errors.Is(err, entity.ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if _, err := lib.Script("../../etc/passwd"); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("path name: %v", err)
	}
}
