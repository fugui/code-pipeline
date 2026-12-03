package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// MockRepoDefaultsConfig 定义为 GitLab 仓库详情补充的企业内网默认扩展字段。
type MockRepoDefaultsConfig struct {
	IsKIA                  bool   `yaml:"is_kia"`
	Security               string `yaml:"security"`
	NetworkType            string `yaml:"network_type"`
	MainRepositoryLanguage string `yaml:"main_repository_language"`
}

// Config 定义 GitLab 本地协议转换代理的运行配置。
type Config struct {
	ListenAddr             string                            `yaml:"listen_addr"`
	UpstreamBaseURL        string                            `yaml:"upstream_base_url"`
	GitLabToken            string                            `yaml:"gitlab_token"`
	Timeout                time.Duration                     `yaml:"timeout"`
	InitRepoWithReadme     bool                              `yaml:"init_repo_with_readme"`
	MockLocalWebhooks      bool                              `yaml:"mock_local_webhooks"`
	WebhookTargetURL       string                            `yaml:"webhook_target_url"`
	ConvertStorageSizeToMB bool                              `yaml:"convert_storage_size_to_mb"`
	AllowLoopbackVerifyURL bool                              `yaml:"allow_loopback_verify_url"`
	MockCommitters         []string                          `yaml:"mock_committers"`
	MockRepoDefaults       MockRepoDefaultsConfig            `yaml:"mock_repo_defaults"`
	MockMRSetting          map[string]interface{}            `yaml:"mock_mr_setting"`
	MockMRSettingOverrides map[string]map[string]interface{} `yaml:"mock_mr_setting_overrides"`
}

// defaultConfig 返回带安全默认开关的初始配置。
func defaultConfig() Config {
	return Config{
		ListenAddr:             ":9080",
		UpstreamBaseURL:        "https://gitlab.com/api/v4",
		Timeout:                30 * time.Second,
		InitRepoWithReadme:     true,
		MockLocalWebhooks:      true,
		WebhookTargetURL:       "http://127.0.0.1:8082/api/webhook",
		ConvertStorageSizeToMB: true,
		AllowLoopbackVerifyURL: false,
		MockRepoDefaults: MockRepoDefaultsConfig{
			IsKIA:                  false,
			Security:               "confidential",
			NetworkType:            "internal",
			MainRepositoryLanguage: "Go",
		},
		MockMRSetting: defaultMRSetting(),
	}
}

// defaultMRSetting 返回符合 codehub.RemoteMrSetting 结构的默认合规 MR 设置。
func defaultMRSetting() map[string]interface{} {
	return map[string]interface{}{
		"merge_request_setting": map[string]interface{}{
			"id":                                     1,
			"project_id":                             0,
			"disable_merge_by_self":                  true,
			"can_force_merge":                        false,
			"reset_approvals_on_push":                true,
			"reset_reviewers_on_push":                false,
			"review_mode":                            "approval",
			"approval_required_reviewers":            1,
			"approval_required_approvers":            1,
			"only_committer_can_approve":             true,
			"committer_must_cast_two_votes":          false,
			"only_allow_merge_if_vote_bigger_than":   1,
			"must_pass_quality_gate":                 true,
			"mr_codecheck":                           true,
			"forced_rebuild_pipeline_before_merge":   true,
			"source_branch_pipeline_must_succeeds":   true,
			"newest_premerge_pipeline_must_succeeds": true,
			"must_relate_issue":                      false,
			"need_all_issues_check_passed":           false,
			"delete_source_branch_when_merged":       true,
			"auto_squash_merge":                      false,
			"forbidden_guest_create_mr":              true,
			"close_issue_when_mr_merged":             false,
			"evaluation_merge_gate":                  true,
		},
		"only_allow_merge_if_all_discussions_are_resolved": true,
		"only_allow_merge_if_pipeline_succeeds":            true,
		"merge_method":                                     "merge",
		"only_allow_merge_if_vote_bigger_than":             1,
	}
}

// LoadConfig 从 YAML 文件与环境变量加载配置，并执行默认值填充与合法性校验。
func LoadConfig(path string) (*Config, error) {
	cfg := defaultConfig()

	if strings.TrimSpace(path) != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读取配置文件失败: %w", err)
		}
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return nil, fmt.Errorf("解析配置文件 YAML 失败: %w", err)
		}
	}

	if v := strings.TrimSpace(os.Getenv("GITLAB_PROXY_LISTEN")); v != "" {
		cfg.ListenAddr = v
	}
	if v := strings.TrimSpace(os.Getenv("GITLAB_PROXY_UPSTREAM")); v != "" {
		cfg.UpstreamBaseURL = v
	}
	if v := strings.TrimSpace(os.Getenv("GITLAB_PROXY_TOKEN")); v != "" {
		cfg.GitLabToken = v
	}

	if err := cfg.normalizeAndValidate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) normalizeAndValidate() error {
	c.ListenAddr = strings.TrimSpace(c.ListenAddr)
	if c.ListenAddr == "" {
		c.ListenAddr = ":9080"
	}

	c.UpstreamBaseURL = strings.TrimRight(strings.TrimSpace(c.UpstreamBaseURL), "/")
	if c.UpstreamBaseURL == "" {
		c.UpstreamBaseURL = "https://gitlab.com/api/v4"
	}

	c.GitLabToken = strings.TrimSpace(c.GitLabToken)
	if c.GitLabToken == "" {
		return fmt.Errorf("gitlab_token 不能为空（请配置 config.yaml 或设置 GITLAB_PROXY_TOKEN）")
	}

	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}

	c.WebhookTargetURL = strings.TrimSpace(c.WebhookTargetURL)
	if c.WebhookTargetURL == "" {
		c.WebhookTargetURL = "http://127.0.0.1:8082/api/webhook"
	}

	if c.MockRepoDefaults.Security == "" {
		c.MockRepoDefaults.Security = "confidential"
	}
	if c.MockRepoDefaults.NetworkType == "" {
		c.MockRepoDefaults.NetworkType = "internal"
	}
	if len(c.MockMRSetting) == 0 {
		c.MockMRSetting = defaultMRSetting()
	}

	return nil
}
