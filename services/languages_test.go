package services

import (
	"reflect"
	"testing"

	"code-pipeline/models"
)

func TestGetSupportedLanguages(t *testing.T) {
	origRuleSets := models.AppConfig.PipelineSystem.RuleSets
	t.Cleanup(func() { models.AppConfig.PipelineSystem.RuleSets = origRuleSets })

	models.AppConfig.PipelineSystem.RuleSets = nil
	if _, err := GetSupportedLanguages(); err == nil {
		t.Fatalf("expected error when rule_sets is empty")
	}

	models.AppConfig.PipelineSystem.RuleSets = map[string]string{
		"PYTHON": "py_1",
		"GO":     "go_1",
		"CPP":    "cpp_1",
	}
	resp, err := GetSupportedLanguages()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"CPP", "GO", "PYTHON"}
	if !reflect.DeepEqual(resp.Langs, want) {
		t.Fatalf("Langs = %v, want %v", resp.Langs, want)
	}
}

func TestValidateLanguageSubset(t *testing.T) {
	if removed := ValidateLanguageSubset("", "Go,Python"); len(removed) != 0 {
		t.Fatalf("expected no removed langs when current is empty, got %v", removed)
	}
	if removed := ValidateLanguageSubset("Go, Python", "python,go,Java"); len(removed) != 0 {
		t.Fatalf("expected superset to pass case-insensitively, got %v", removed)
	}
	if removed := ValidateLanguageSubset("Go,Python", ""); len(removed) != 2 {
		t.Fatalf("expected all 2 langs marked removed when new is empty, got %v", removed)
	}
	removed := ValidateLanguageSubset("Go,Python", "Go")
	if !reflect.DeepEqual(removed, []string{"Python"}) {
		t.Fatalf("removed = %v, want [Python]", removed)
	}
}

func TestCanonicalLanguages(t *testing.T) {
	a := CanonicalLanguages(" python , Go, go , ")
	b := CanonicalLanguages("GO,PYTHON")
	if a != "GO,PYTHON" || a != b {
		t.Fatalf("CanonicalLanguages mismatch: a=%q b=%q", a, b)
	}
}
