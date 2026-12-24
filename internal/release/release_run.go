package release

import (
	"fmt"
	"path"
	"strings"

	"github.com/monkescience/yeet/internal/config"
	"github.com/monkescience/yeet/internal/version"
)

type releaseRun struct {
	baseBranch     string
	combinedBranch string
	channelName    string
	prerelease     string
	autoMerge      autoMergeSettings
	changelogFile  string
}

type autoMergeSettings struct {
	enabled bool
	mode    config.AutoMergeMode
	method  config.AutoMergeMethod
}

func resolveRun(cfg *config.Config, currentBranch string, options Options) (releaseRun, error) {
	autoMergeMode := options.ResolveAutoMerge(cfg.Release)
	run := releaseRun{
		baseBranch: strings.TrimSpace(cfg.Branch),
		autoMerge: autoMergeSettings{
			enabled: autoMergeMode != AutoMergeModeOff,
			mode:    options.resolveAutoMergeMode(cfg.Release),
			method:  cfg.Release.AutoMergeMethod,
		},
	}

	if options.AutoMergeMethod != nil {
		run.autoMerge.method = config.AutoMergeMethod(*options.AutoMergeMethod)
	}

	err := config.ValidateAutoMergeMode(run.autoMerge.mode)
	if err != nil {
		//nolint:wrapcheck // Config owns this user-facing validation error.
		return releaseRun{}, err
	}

	err = config.ValidateAutoMergeMethod(run.autoMerge.method)
	if err != nil {
		//nolint:wrapcheck // Config owns this user-facing validation error.
		return releaseRun{}, err
	}

	err = resolveRunChannel(&run, cfg, strings.TrimSpace(currentBranch), options)
	if err != nil {
		return releaseRun{}, err
	}

	tmpl, err := newReleaseBranchTemplate(cfg.Release.BranchTemplate)
	if err != nil {
		return releaseRun{}, err
	}

	run.combinedBranch, err = renderReleaseBranch(tmpl, run.baseBranch, run.channelName, "")
	if err != nil {
		if cfg.Release.PullRequestMode == config.PullRequestModeIndependent {
			return run, nil
		}

		return releaseRun{}, err
	}

	return run, nil
}

func resolveRunChannel(
	run *releaseRun,
	cfg *config.Config,
	currentBranch string,
	options Options,
) error {
	if options.Channel != nil {
		return resolveExplicitRunChannel(run, cfg, currentBranch, options)
	}

	if currentBranch == run.baseBranch || currentBranch == "" && len(cfg.Release.Channels) == 0 {
		return nil
	}

	for channelName, channel := range cfg.Release.Channels {
		if currentBranch != strings.TrimSpace(channel.Branch) {
			continue
		}

		return selectRunChannel(run, channelName, channel)
	}

	if options.DryRun {
		return nil
	}

	return &SelectionError{Branch: currentBranch, Problem: "branch is not configured for releases", cause: fmt.Errorf(
		"%w: %q. Configure it as branch or release.channels.<name>.branch, or run --dry-run",
		errUnconfiguredReleaseBranch,
		currentBranch,
	)}
}

func resolveExplicitRunChannel(
	run *releaseRun,
	cfg *config.Config,
	currentBranch string,
	options Options,
) error {
	channelName := strings.TrimSpace(*options.Channel)

	channel, exists := cfg.Release.Channels[channelName]
	if !exists {
		return &SelectionError{Channel: channelName, cause: fmt.Errorf("%w: %q", errUnknownReleaseChannel, channelName)}
	}

	channelBranch := strings.TrimSpace(channel.Branch)
	if !options.DryRun && currentBranch != channelBranch {
		return &SelectionError{Channel: channelName, Branch: currentBranch, ExpectedBranch: channelBranch, cause: fmt.Errorf(
			"%w: channel %q must run on branch %q, got %q",
			errUnconfiguredReleaseBranch,
			channelName,
			channelBranch,
			currentBranch,
		)}
	}

	return selectRunChannel(run, channelName, channel)
}

func selectRunChannel(run *releaseRun, name string, channel config.ReleaseChannelConfig) error {
	run.baseBranch = strings.TrimSpace(channel.Branch)
	run.channelName = strings.TrimSpace(name)
	run.prerelease = strings.TrimSpace(channel.Prerelease)

	if strings.TrimSpace(channel.ChangelogFile) == "" {
		return nil
	}

	changelogFile, err := config.NormalizeRepoFilePath(channel.ChangelogFile)
	if err != nil {
		//nolint:wrapcheck // config supplies the typed validation context.
		return config.InvalidWithCausef(err, "release.channels.%s.changelog_file is invalid", run.channelName)
	}

	run.changelogFile = changelogFile

	return nil
}

func (r releaseRun) branchConfigKey() string {
	if r.channelName == "" {
		return "branch"
	}

	return "release.channels." + r.channelName + ".branch"
}

func (r releaseRun) isPrerelease() bool {
	return r.prerelease != ""
}

func (r releaseRun) withChannelChangelogs(
	targets map[string]config.ResolvedTarget,
	strategies map[string]version.Strategy,
) (map[string]config.ResolvedTarget, error) {
	if r.channelName == "" {
		return targets, nil
	}

	channelTargets := make(map[string]config.ResolvedTarget, len(targets))
	for targetID, target := range targets {
		if !strategies[targetID].SupportsPrerelease() {
			//nolint:wrapcheck // config supplies the typed validation context.
			return nil, config.Invalidf("prerelease channel %q does not support target %q with %q versioning", r.channelName,
				targetID,
				target.Versioning,
			)
		}

		if r.changelogFile != "" {
			target.Changelog.File = r.changelogFile
		} else {
			target.Changelog.File = channelChangelogFile(target.Changelog.File, r.channelName)
		}

		channelTargets[targetID] = target
	}

	return channelTargets, nil
}

func channelChangelogFile(changelogFile string, channelName string) string {
	dir, file := path.Split(changelogFile)
	ext := path.Ext(file)

	base := strings.TrimSuffix(file, ext)
	if base == "" {
		return changelogFile
	}

	return dir + base + "." + channelName + ext
}
