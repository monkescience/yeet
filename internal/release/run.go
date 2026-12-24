package release

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/monkescience/yeet/internal/config"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/history"
	"github.com/monkescience/yeet/internal/provider"
)

var (
	errUnconfiguredReleaseBranch = errors.New("branch is not configured for releases")
	errUnknownReleaseChannel     = errors.New("unknown release channel")
)

type Options struct {
	DryRun            bool
	Provider          *string
	RepositoryRemote  *string
	RepositoryHost    *string
	RepositoryOwner   *string
	RepositoryRepo    *string
	RepositoryProject *string
	AutoMerge         *bool
	AutoMergeMode     *string
	AutoMergeMethod   *string
	Channel           *string
	Targets           []string
}

func Run(ctx context.Context, configPath string, options Options) (*Result, error) {
	result, resolvedConfigPath, err := rawRun(ctx, configPath, options)
	if err != nil {
		return result, classifyFailure(resolvedConfigPath, err)
	}

	return result, nil
}

func rawRun(ctx context.Context, configPath string, options Options) (*Result, string, error) {
	cfg, run, resolvedConfigPath, err := prepareWithPath(ctx, configPath, options)
	if err != nil {
		return nil, resolvedConfigPath, err
	}

	p, resolvedProvider, err := provider.Open(ctx, cfg, run.combinedBranch, repositoryOverrides(options))
	if err != nil {
		if errors.Is(err, config.ErrInvalidConfig) {
			return nil, resolvedConfigPath, operationFailed("validate release options",
				fmt.Errorf("invalid release options: %w", err))
		}

		return nil, resolvedConfigPath, operationFailed("set up provider", fmt.Errorf("provider setup failed: %w", err))
	}

	core, err := newReleaseCore(ctx, cfg, p, run)
	if err != nil {
		return nil, resolvedConfigPath, operationFailed("resolve release targets", err)
	}

	selection, err := selectTargets(core, options.Targets)
	if err != nil {
		return nil, resolvedConfigPath, operationFailed("select release targets", err)
	}

	historySource, superseded, err := openHistory(ctx, p, run, options.DryRun)
	if err != nil {
		return nil, resolvedConfigPath, operationFailed("validate checkout", err)
	}

	if superseded != nil {
		return &Result{
			BaseBranch: run.baseBranch,
			Provider:   resolvedProvider,
			Superseded: superseded,
		}, resolvedConfigPath, nil
	}

	r, err := newReleaser(core, historySource, p)
	if err != nil {
		return nil, resolvedConfigPath, operationFailed("prepare release text", err)
	}

	result, err := r.releaseTargets(ctx, options.DryRun, selection)
	if err != nil {
		if result != nil {
			result.Provider = resolvedProvider
		}

		return result, resolvedConfigPath, err
	}

	result.Provider = resolvedProvider

	return result, resolvedConfigPath, nil
}

func openHistory(
	ctx context.Context,
	remote history.Remote,
	run releaseRun,
	dryRun bool,
) (*history.Source, *SupersededCheckout, error) {
	source, err := historyOpener(dryRun)(ctx, remote, run.baseBranch, ".")
	if err == nil {
		return source, nil, nil
	}

	checkout, ok := errors.AsType[*history.CheckoutError](err)
	if ok && checkout.Problem == history.CheckoutProblemSuperseded {
		return nil, &SupersededCheckout{
			Branch:     checkout.Branch,
			LocalHead:  checkout.LocalHead,
			RemoteHead: checkout.RemoteHead,
		}, nil
	}

	if ok && provider.IsUnavailable(checkout.Err) {
		return nil, nil, checkout.Err
	}

	err = fmt.Errorf("validate checkout: %w", err)
	if !ok && errors.Is(err, forge.ErrRefNotFound) {
		err = &BranchNotFoundError{Branch: run.baseBranch, ConfigKey: run.branchConfigKey(), cause: err}
	}

	return nil, nil, err
}

func historyOpener(dryRun bool) func(context.Context, history.Remote, string, string) (*history.Source, error) {
	if dryRun {
		return history.OpenDryRun
	}

	return history.Open
}

func repositoryOverrides(options Options) provider.RepositoryOverrides {
	return provider.RepositoryOverrides{
		Provider: options.Provider,
		Remote:   options.RepositoryRemote,
		Host:     options.RepositoryHost,
		Owner:    options.RepositoryOwner,
		Repo:     options.RepositoryRepo,
		Project:  options.RepositoryProject,
	}
}

func prepareWithPath(
	ctx context.Context,
	configPath string,
	options Options,
) (*config.Config, releaseRun, string, error) {
	cfg, resolvedConfigPath, err := config.LoadResolved(ctx, configPath)
	if err != nil {
		return nil, releaseRun{}, resolvedConfigPath, operationFailed("load release config",
			fmt.Errorf("load release config: %w", err))
	}

	logRun(ctx, resolvedConfigPath, options)

	err = cfg.Validate()
	if err != nil {
		return nil, releaseRun{}, resolvedConfigPath, operationFailed("validate release options",
			fmt.Errorf("invalid release options: %w", err))
	}

	err = validateReleaseBranchTemplates(cfg)
	if err != nil {
		return nil, releaseRun{}, resolvedConfigPath, operationFailed("validate release options",
			fmt.Errorf("invalid release options: %w", err))
	}

	currentBranch, branchErr := currentGitBranch(ctx)
	if branchErr != nil {
		if !options.DryRun && (errors.Is(branchErr, errCINonBranchRef) || len(cfg.Release.Channels) > 0) {
			return nil, releaseRun{}, resolvedConfigPath, operationFailed("resolve current branch",
				fmt.Errorf("resolve current branch: %w", branchErr))
		}

		slog.DebugContext(ctx, "could not determine current branch (using configured default branch)",
			slog.Any("error", branchErr),
		)
	}

	run, err := resolveRun(cfg, currentBranch, options)
	if err != nil {
		return nil, releaseRun{}, resolvedConfigPath, operationFailed("validate release options",
			fmt.Errorf("invalid release options: %w", err))
	}

	return cfg, run, resolvedConfigPath, nil
}

func logRun(ctx context.Context, configPath string, options Options) {
	attrs := []any{
		slog.String("config", configPath),
		slog.Bool("dry_run", options.DryRun),
	}

	overrides := make([]string, 0)

	for _, override := range []struct {
		name string
		set  bool
	}{
		{"provider", options.Provider != nil},
		{"remote", options.RepositoryRemote != nil},
		{"host", options.RepositoryHost != nil},
		{"owner", options.RepositoryOwner != nil},
		{"repo", options.RepositoryRepo != nil},
		{"project", options.RepositoryProject != nil},
	} {
		if override.set {
			overrides = append(overrides, override.name)
		}
	}

	if len(overrides) > 0 {
		attrs = append(attrs, slog.Any("overrides", overrides))
	}

	if options.Channel != nil {
		attrs = append(attrs, slog.String("channel", *options.Channel))
	}

	if len(options.Targets) > 0 {
		attrs = append(attrs, slog.Any("targets", options.Targets))
	}

	slog.DebugContext(ctx, "running release command", attrs...)
}
