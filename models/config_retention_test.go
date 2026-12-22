package models

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEffectiveMrEventRetentionDays(t *testing.T) {
	var nilCfg *Config
	if got := nilCfg.EffectiveMrEventRetentionDays(); got != DefaultMrEventRetentionDays {
		t.Fatalf("nil config expected %d, got %d", DefaultMrEventRetentionDays, got)
	}

	cases := []struct {
		name string
		raw  int
		want int
	}{
		{name: "zero defaults to 15", raw: 0, want: 15},
		{name: "explicit positive", raw: 30, want: 30},
		{name: "explicit -1 disables auto cleanup", raw: -1, want: 0},
		{name: "explicit negative disables auto cleanup", raw: -10, want: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{}
			cfg.Governance.MrEventRetentionDays = tc.raw
			if got := cfg.EffectiveMrEventRetentionDays(); got != tc.want {
				t.Fatalf("raw=%d: expected %d, got %d", tc.raw, tc.want, got)
			}
		})
	}
}

func TestLoadConfig_MrEventRetentionDays(t *testing.T) {
	orig := AppConfig
	t.Cleanup(func() { AppConfig = orig })

	baseBytes, err := os.ReadFile("../config.yaml.example")
	if err != nil {
		t.Fatalf("failed to read config.yaml.example: %v", err)
	}
	baseYAML := string(baseBytes)

	cases := []struct {
		name       string
		replaceVal string
		removeLine bool
		want       int
	}{
		{
			name:       "omitted defaults to 15",
			removeLine: true,
			want:       15,
		},
		{
			name:       "explicit 30",
			replaceVal: "  mr_event_retention_days: 30",
			want:       30,
		},
		{
			name:       "explicit -1 keeps disabled",
			replaceVal: "  mr_event_retention_days: -1",
			want:       -1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			AppConfig = Config{}
			lines := strings.Split(baseYAML, "\n")
			filtered := make([]string, 0, len(lines))
			for _, line := range lines {
				if strings.HasPrefix(strings.TrimSpace(line), "mr_event_retention_days:") {
					if tc.removeLine {
						continue
					}
					filtered = append(filtered, tc.replaceVal)
					continue
				}
				filtered = append(filtered, line)
			}

			cfgPath := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(cfgPath, []byte(strings.Join(filtered, "\n")), 0o600); err != nil {
				t.Fatalf("write temp config: %v", err)
			}
			if err := LoadConfig(cfgPath); err != nil {
				t.Fatalf("LoadConfig failed: %v", err)
			}
			if AppConfig.Governance.MrEventRetentionDays != tc.want {
				t.Fatalf("expected raw MrEventRetentionDays=%d, got %d", tc.want, AppConfig.Governance.MrEventRetentionDays)
			}
			wantEffective := tc.want
			if tc.want < 0 {
				wantEffective = 0
			}
			if got := AppConfig.EffectiveMrEventRetentionDays(); got != wantEffective {
				t.Fatalf("expected effective=%d, got %d", wantEffective, got)
			}
		})
	}
}
