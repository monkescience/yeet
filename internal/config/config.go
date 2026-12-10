package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/monkescience/yeet/internal/commit"
	"github.com/monkescience/yeet/internal/versionfile"
	"go.yaml.in/yaml/v4"
)

const DefaultFile = ".yeet.yaml"

const BreakingSectionKey = "breaking"

const (
	commitTypeFeat   = "feat"
	commitTypeFix    = "fix"
	commitTypePerf   = "perf"
	commitTypeRevert = "revert"
)

type VersioningStrategy string

const (
	VersioningSemver VersioningStrategy = "semver"
	VersioningCalVer VersioningStrategy = "calver"
)

type ProviderType string

const (
	ProviderAuto        ProviderType = "auto"
	ProviderGitHub      ProviderType = "github"
	ProviderGitLab      ProviderType = "gitlab"
	ProviderAzureDevOps ProviderType = "azuredevops"
)

type AutoMergeMethod string

const (
	AutoMergeMethodAuto   AutoMergeMethod = "auto"
	AutoMergeMethodSquash AutoMergeMethod = "squash"
	AutoMergeMethodRebase AutoMergeMethod = "rebase"
	AutoMergeMethodMerge  AutoMergeMethod = "merge"
)

type AutoMergeMode string

const (
	AutoMergeModeProvider AutoMergeMode = "provider"
	AutoMergeModeDirect   AutoMergeMode = "direct"
)

type PullRequestMode string

const (
	PullRequestModeCombined    PullRequestMode = "combined"
	PullRequestModeIndependent PullRequestMode = "independent"
)

type Config struct {
	Versioning                 VersioningStrategy `yaml:"versioning"`
	Branch                     string             `yaml:"branch"`
	Timezone                   string             `yaml:"timezone"`
	Provider                   ProviderType       `yaml:"provider"`
	PreMajorBreakingBumpsMinor bool               `yaml:"pre_major_breaking_bumps_minor"`
	PreMajorFeaturesBumpPatch  bool               `yaml:"pre_major_features_bump_patch"`
	BumpTypes                  BumpTypesConfig    `yaml:"bump_types"`
	Repository                 RepositoryConfig   `yaml:"repository"`
	Network                    NetworkConfig      `yaml:"network"`
	Telemetry                  TelemetryConfig    `yaml:"telemetry,omitempty"`
	VersionFiles               []VersionFile      `yaml:"version_files,omitempty"`
	Release                    ReleaseConfig      `yaml:"release"`
	Changelog                  ChangelogConfig    `yaml:"changelog"`
	CalVer                     CalVerConfig       `yaml:"calver"`
	Targets                    map[string]Target  `yaml:"targets"`
}

type TelemetryConfig struct {
	Enabled *bool `yaml:"enabled,omitempty"`
}

type NetworkConfig struct {
	RequestTimeout time.Duration      `yaml:"request_timeout"`
	Retry          NetworkRetryConfig `yaml:"retry"`
}

type NetworkRetryConfig struct {
	MaxAttempts int           `yaml:"max_attempts"`
	MinBackoff  time.Duration `yaml:"min_backoff"`
	MaxBackoff  time.Duration `yaml:"max_backoff"`
}

type VersionFileFormat = versionfile.Format

const (
	VersionFileFormatMarkers = versionfile.FormatMarkers
	VersionFileFormatJSON    = versionfile.FormatJSON
)

type VersionFile struct {
	Path        string            `yaml:"path"`
	Format      VersionFileFormat `yaml:"format,omitempty"`
	JSONPointer string            `yaml:"json_pointer,omitempty"`
}

func (v *VersionFile) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		var path string

		err := value.Decode(&path)
		if err != nil {
			return fmt.Errorf("decode version file path: %w", err)
		}

		*v = VersionFile{Path: path, Format: VersionFileFormatMarkers}

		return nil
	}

	type versionFile VersionFile

	var decoded versionFile

	err := value.Decode(&decoded)
	if err != nil {
		return fmt.Errorf("decode version file: %w", err)
	}

	*v = VersionFile(decoded)

	return nil
}

type TargetType string

const (
	TargetTypePath    TargetType = "path"
	TargetTypeDerived TargetType = "derived"
)

type Target struct {
	Type                       TargetType         `yaml:"type"`
	Path                       string             `yaml:"path,omitempty"`
	TagPrefix                  string             `yaml:"tag_prefix,omitempty"`
	Versioning                 VersioningStrategy `yaml:"versioning,omitempty"`
	PreMajorBreakingBumpsMinor *bool              `yaml:"pre_major_breaking_bumps_minor,omitempty"`
	PreMajorFeaturesBumpPatch  *bool              `yaml:"pre_major_features_bump_patch,omitempty"`
	VersionFiles               []VersionFile      `yaml:"version_files,omitempty"`
	Changelog                  ChangelogConfig    `yaml:"changelog,omitempty"`
	CalVer                     CalVerConfig       `yaml:"calver,omitempty"`
	ExcludePaths               []string           `yaml:"exclude_paths,omitempty"`
	Includes                   []string           `yaml:"includes,omitempty"`
}

type ResolvedTarget struct {
	ID                         string
	Type                       TargetType
	Path                       string
	TagPrefix                  string
	Versioning                 VersioningStrategy
	PreMajorBreakingBumpsMinor bool
	PreMajorFeaturesBumpPatch  bool
	VersionFiles               []VersionFile
	Changelog                  ChangelogConfig
	CalVer                     CalVerConfig
	ExcludePaths               []string
	Includes                   []string
}

type RepositoryConfig struct {
	Remote      string                       `yaml:"remote"`
	GitHub      *GitHubRepositoryConfig      `yaml:"github,omitempty"`
	GitLab      *GitLabRepositoryConfig      `yaml:"gitlab,omitempty"`
	AzureDevOps *AzureDevOpsRepositoryConfig `yaml:"azuredevops,omitempty"`
}

type GitHubRepositoryConfig struct {
	Host    string `yaml:"host,omitempty"`
	APIURL  string `yaml:"api_url,omitempty"`
	WebURL  string `yaml:"web_url,omitempty"`
	Owner   string `yaml:"owner,omitempty"`
	Repo    string `yaml:"repo,omitempty"`
	Project string `yaml:"project,omitempty"`
}

type GitLabRepositoryConfig struct {
	Host    string `yaml:"host,omitempty"`
	APIURL  string `yaml:"api_url,omitempty"`
	WebURL  string `yaml:"web_url,omitempty"`
	Project string `yaml:"project,omitempty"`
}

type AzureDevOpsRepositoryConfig struct {
	Host         string `yaml:"host,omitempty"`
	APIURL       string `yaml:"api_url,omitempty"`
	WebURL       string `yaml:"web_url,omitempty"`
	Organization string `yaml:"organization,omitempty"`
	Project      string `yaml:"project,omitempty"`
	Repo         string `yaml:"repo,omitempty"`
	Collection   string `yaml:"collection,omitempty"`
}

type ReleaseConfig struct {
	PullRequestMode    PullRequestMode                 `yaml:"pull_request_mode"`
	Groups             map[string]ReleaseGroupConfig   `yaml:"groups,omitempty"`
	Labels             ReleaseLabelsConfig             `yaml:"labels"`
	BranchTemplate     string                          `yaml:"branch_template"`
	NameTemplate       string                          `yaml:"name_template"`
	MergePolling       ReleaseMergePollingConfig       `yaml:"merge_polling"`
	PRTitle            string                          `yaml:"pr_title"`
	PRTitleGroup       string                          `yaml:"pr_title_group"`
	CommitSubject      string                          `yaml:"commit_subject"`
	CommitSubjectGroup string                          `yaml:"commit_subject_group"`
	AutoMerge          bool                            `yaml:"auto_merge"`
	AutoMergeMode      AutoMergeMode                   `yaml:"auto_merge_mode"`
	AutoMergeMethod    AutoMergeMethod                 `yaml:"auto_merge_method"`
	PRBodyHeader       string                          `yaml:"pr_body_header"`
	PRBodyFooter       string                          `yaml:"pr_body_footer"`
	PRBodyMaxLength    int                             `yaml:"pr_body_max_length"`
	Reviewers          []string                        `yaml:"reviewers,omitempty"`
	Channels           map[string]ReleaseChannelConfig `yaml:"channels,omitempty"`
}

type ReleaseGroupConfig struct {
	Targets []string `yaml:"targets"`
}

type ReleaseMergePollingConfig struct {
	InitialInterval time.Duration `yaml:"initial_interval"`
	MaxInterval     time.Duration `yaml:"max_interval"`
	Timeout         time.Duration `yaml:"timeout"`
}

type ReleaseLabelsConfig struct {
	Pending string   `yaml:"pending"`
	Tagged  string   `yaml:"tagged"`
	Yeet    bool     `yaml:"yeet"`
	Extra   []string `yaml:"extra,omitempty"`
}

type ReleaseChannelConfig struct {
	Branch        string `yaml:"branch"`
	Prerelease    string `yaml:"prerelease"`
	ChangelogFile string `yaml:"changelog_file,omitempty"`
}

type ChangelogConfig struct {
	File       string            `yaml:"file"`
	Include    []string          `yaml:"include"`
	Sections   map[string]string `yaml:"sections"`
	References ReferencesConfig  `yaml:"references"`
}

type ReferencesConfig struct {
	Patterns []ReferencePattern `yaml:"patterns,omitempty"`
	Footers  map[string]string  `yaml:"footers,omitempty"`
}

type ReferencePattern struct {
	Pattern string `yaml:"pattern"`
	URL     string `yaml:"url"`
}

type BumpTypesConfig struct {
	Minor []string `yaml:"minor"`
	Patch []string `yaml:"patch"`
}

func (b BumpTypesConfig) ToBumpMapping() commit.BumpMapping {
	m := make(commit.BumpMapping, len(b.Minor)+len(b.Patch))

	for _, t := range b.Minor {
		m[t] = commit.BumpMinor
	}

	for _, t := range b.Patch {
		m[t] = commit.BumpPatch
	}

	return m
}

type CalVerConfig struct {
	Format string `yaml:"format"`
}

var (
	ErrInvalidConfig          = errors.New("invalid config")
	errEmptyRepoPath          = errors.New("must not be empty")
	errPathMustBeRepoRelative = errors.New("must be repo-relative")
	errPathMustReferToFile    = errors.New("must refer to a file")
)

func loadFile(ctx context.Context, path string, logLoad bool) (*Config, error) {
	if logLoad {
		slog.DebugContext(ctx, "config: loading file", slog.String("path", path))
	}

	data, err := os.ReadFile(path) //nolint:gosec // path is from user config, not user input
	if err != nil {
		return nil, fmt.Errorf("read config file %s: %w", path, err)
	}

	cfg, err := parse(data)
	if err != nil {
		return nil, err
	}

	if logLoad {
		slog.DebugContext(ctx, "config: loaded file",
			slog.String("path", path),
			slog.Int("bytes", len(data)),
			slog.Int("targets", len(cfg.Targets)),
		)
	}

	return cfg, nil
}

func parse(data []byte) (*Config, error) {
	var doc yaml.Node

	err := decodeSingleYAMLDocument(data, &doc)
	if err != nil {
		return nil, err
	}

	var instance any
	if doc.Kind != 0 {
		err = doc.Decode(&instance)
		if err != nil {
			return nil, InvalidWithCausef(err, "%s", describeDecodeFailure(err))
		}
	}

	err = validateAgainstSchema(instance, &doc)

	var deferredValidationErr *ValidationError
	if err != nil {
		deferredValidationErr, _ = errors.AsType[*ValidationError](err)
		if deferredValidationErr == nil || !deferredValidationErr.deferToDecoder {
			return nil, err
		}
	}

	cfg := Default()

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	err = decoder.Decode(cfg)
	if err != nil {
		load, single := singleLoadError(err)
		if single && deferredValidationErr != nil && unknownFieldMessage(load.Message) {
			return nil, InvalidWithCausef(err, "%s", deferredValidationErr.Problem)
		}

		return nil, InvalidWithCausef(err, "%s", describeDecodeFailure(err))
	}

	err = validateRepositorySubsection(&cfg.Repository, cfg.Provider)
	if err != nil {
		return nil, err
	}

	err = cfg.Validate()
	if err != nil {
		return nil, err
	}

	if deferredValidationErr != nil {
		return nil, deferredValidationErr
	}

	return cfg, nil
}

func decodeSingleYAMLDocument(data []byte, target any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))

	err := decoder.Decode(target)
	if errors.Is(err, io.EOF) {
		return nil
	}

	if err != nil {
		return InvalidWithCausef(err, "%s", describeDecodeFailure(err))
	}

	var extra any

	extraErr := decoder.Decode(&extra)
	if errors.Is(extraErr, io.EOF) {
		return nil
	}

	if extraErr != nil {
		return InvalidWithCausef(
			extraErr,
			"config must contain a single YAML document: %s",
			describeDecodeFailure(extraErr),
		)
	}

	return Invalidf("config must contain a single YAML document")
}
