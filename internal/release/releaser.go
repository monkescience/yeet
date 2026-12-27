package release

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/monkescience/yeet/internal/changelog"
	"github.com/monkescience/yeet/internal/commit"
	"github.com/monkescience/yeet/internal/config"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/version"
)

var (
	errNilHistorySource          = errors.New("history source is required")
	errInvalidReleaseAs          = version.ErrInvalidReleaseAs
	errConflictingReleaseAs      = version.ErrConflictingReleaseAs
	ErrMultiplePendingReleasePRs = errors.New("multiple pending release PRs found")
	errUnknownTarget             = errors.New("unknown target")
	errConflictingFileUpdate     = errors.New("conflicting file update")
)

type Result struct {
	BaseBranch      string
	Provider        config.ProviderType
	PullRequestMode config.PullRequestMode
	Plans           []TargetPlan
	Units           []UnitResult
	Text            *RenderedRelease
	PullRequest     *forge.PullRequest
	Releases        []FinalizedRelease
	PendingTags     []forge.TagRef
	Superseded      *SupersededCheckout
}

type SupersededCheckout struct {
	Branch     string
	LocalHead  string
	RemoteHead string
}

type UnitResult struct {
	Unit        string
	Plans       []TargetPlan
	Text        *RenderedRelease
	PullRequest *forge.PullRequest
	Releases    []FinalizedRelease
	Error       error
}

type FinalizedRelease struct {
	TargetID  string
	CommitSHA string
	Release   *forge.Release
}

type TargetPlan struct {
	ID              string
	Type            config.TargetType
	CurrentVersion  string
	NextVersion     string
	NextTag         string
	BumpType        commit.BumpType
	CommitCount     int
	Entry           changelog.Entry
	PREntry         changelog.Entry
	PRCompareRef    string
	ChangelogFile   string
	IncludedTargets []string
	commitHashes    []string
	previousRef     string
}

type releaser struct {
	core      *releaseCore
	source    releaseSource
	lifecycle *releaseUnitLifecycle
}

func newReleaseCore(
	ctx context.Context,
	cfg *config.Config,
	metadata repoMetadataProvider,
	run releaseRun,
) (*releaseCore, error) {
	return newReleaseCoreAt(ctx, cfg, metadata, run, time.Now())
}

func newReleaseCoreAt(
	ctx context.Context,
	cfg *config.Config,
	metadata repoMetadataProvider,
	run releaseRun,
	now time.Time,
) (*releaseCore, error) {
	location, err := cfg.TimeLocation()
	if err != nil {
		return nil, fmt.Errorf("resolve release timezone: %w", err)
	}

	targets, err := cfg.ResolvedTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolve release targets: %w", err)
	}

	releaseTime := now.In(location)

	strategies, err := newVersionStrategies(targets, func() time.Time { return releaseTime })
	if err != nil {
		return nil, err
	}

	targets, err = run.withChannelChangelogs(targets, strategies)
	if err != nil {
		return nil, err
	}

	return &releaseCore{
		cfg:         cfg,
		run:         run,
		targets:     targets,
		strategies:  strategies,
		layout:      cfg.ReleaseLayout(),
		metadata:    metadata,
		releaseTime: releaseTime,
	}, nil
}

func newReleaser(
	core *releaseCore,
	source releaseSource,
	forge releaseForge,
) (*releaser, error) {
	if source == nil {
		return nil, errNilHistorySource
	}

	text, err := newReleaseText(core)
	if err != nil {
		return nil, err
	}

	publisher := newReleasePublisher(core, text, forge, source)

	return &releaser{
		core:      core,
		source:    source,
		lifecycle: newReleaseUnitLifecycle(core, text, source, forge, publisher),
	}, nil
}

func (r *releaser) releaseTargets(ctx context.Context, dryRun bool, selection releaseSelection) (*Result, error) {
	if dryRun {
		return r.releaseDryRun(ctx, selection)
	}

	configuredUnits, err := configuredReleaseUnits(r.core)
	if err != nil {
		return nil, operationFailed("resolve release units", err)
	}

	finalization, err := r.lifecycle.finalize(ctx, configuredUnits)
	if errors.Is(err, forge.ErrNoPR) {
		err = nil
	}

	if err != nil {
		return r.resultForFinalizationError(finalization), operationFailed("finalize merged release", err)
	}

	plans, err := analyze(ctx, r.core, r.source, selection, publishedTagRefs(finalization.releases))
	if err != nil {
		return r.resultForFinalizationError(finalization), operationFailed("analyze release history", err)
	}

	units, err := planReleaseUnits(r.core, plans)
	if err != nil {
		return nil, operationFailed("plan release units", err)
	}

	err = r.validateReleaseFiles(ctx, units)
	if err != nil {
		return r.resultForFinalizationError(finalization), operationFailed("validate release files", err)
	}

	applied, err := r.lifecycle.apply(ctx, units)
	if err != nil && len(applied.units) == 0 {
		return nil, err
	}

	result := r.resultForBatches(plans, applied, finalization)
	if err != nil && r.core.cfg.Release.PullRequestMode != config.PullRequestModeIndependent {
		return nil, err
	}

	return result, err
}

func (r *releaser) releaseDryRun(
	ctx context.Context,
	selection releaseSelection,
) (*Result, error) {
	configuredUnits, err := configuredReleaseUnits(r.core)
	if err != nil {
		return nil, operationFailed("resolve release units", err)
	}

	pendingTags, err := r.lifecycle.pendingFinalizationTags(ctx, configuredUnits)
	if err != nil {
		return nil, operationFailed("inspect merged release", err)
	}

	plans, err := analyze(ctx, r.core, r.source, selection, pendingTags)
	if err != nil {
		return nil, operationFailed("analyze release history", err)
	}

	units, err := planReleaseUnits(r.core, plans)
	if err != nil {
		return nil, operationFailed("plan release units", err)
	}

	err = r.validateReleaseFiles(ctx, units)
	if err != nil {
		return nil, operationFailed("validate release files", err)
	}

	preview, err := r.lifecycle.preview(ctx, units)
	if err != nil {
		return nil, operationFailed("render release", err)
	}

	result := r.resultForBatches(plans, preview, releaseUnitBatchOutcome{})
	result.PendingTags = pendingTags

	return result, nil
}

func (r *releaser) validateReleaseFiles(ctx context.Context, units []releaseUnit) error {
	errs := make([]error, 0)

	for _, unit := range units {
		unitErr := r.validateUnitReleaseFiles(ctx, unit)
		if unitErr != nil {
			errs = append(errs, r.lifecycle.unitError(unit.ID, "file preflight", unitErr))
		}
	}

	return errors.Join(errs...)
}

func (r *releaser) validateUnitReleaseFiles(ctx context.Context, unit releaseUnit) error {
	errs := make([]error, 0)
	seen := make(map[string]struct{})

	for _, plan := range unit.Plans {
		target, exists := r.core.targets[plan.ID]
		if !exists {
			errs = append(errs, unknownTargetError(plan.ID, ""))

			continue
		}

		err := r.validateReleaseFile(ctx, seen, FileRoleChangelog, target.ID, target.Changelog.File)
		if err != nil {
			errs = append(errs, err)
		}

		for _, versionFile := range target.VersionFiles {
			err = r.validateReleaseFile(ctx, seen, FileRoleVersionFile, target.ID, versionFile.Path)
			if err != nil {
				errs = append(errs, err)
			}
		}
	}

	return errors.Join(errs...)
}

func (r *releaser) validateReleaseFile(
	ctx context.Context,
	seen map[string]struct{},
	role FileRole,
	targetID, path string,
) error {
	if _, checked := seen[path]; checked {
		return nil
	}

	seen[path] = struct{}{}

	_, err := r.source.GetFile(ctx, path)
	if err == nil || errors.Is(err, forge.ErrFileNotFound) {
		return nil
	}

	symlinkErr := symlinkFileError(role, targetID, err)
	if symlinkErr != nil {
		return symlinkErr
	}

	if role == FileRoleVersionFile {
		return &VersionFileError{Target: targetID, Path: path, cause: fmt.Errorf("get version file %s: %w", path, err)}
	}

	return operationFailed("read changelog", fmt.Errorf("get changelog file %s: %w", path, err))
}

func (r *releaser) resultForBatches(
	plans []TargetPlan,
	applied releaseUnitBatchOutcome,
	finalized releaseUnitBatchOutcome,
) *Result {
	result := &Result{
		BaseBranch:      r.core.run.baseBranch,
		PullRequestMode: r.core.cfg.Release.PullRequestMode,
		Plans:           slices.Clone(plans),
		Units:           make([]UnitResult, 0, len(applied.units)),
	}

	for _, outcome := range applied.units {
		result.Units = append(result.Units, unitResultFromOutcome(outcome))
		r.replaceResultPlans(result, outcome.plans)
	}

	result.Releases = append(result.Releases, finalized.releases...)
	result.Releases = append(result.Releases, applied.releases...)
	r.mergeFinalizationOutcomes(result, finalized.units)
	r.setLegacyResultFields(result)

	return result
}

func unitResultFromOutcome(outcome releaseUnitOutcome) UnitResult {
	return UnitResult{
		Unit:        outcome.unit,
		Plans:       slices.Clone(outcome.plans),
		Text:        outcome.text,
		PullRequest: outcome.pullRequest,
		Releases:    slices.Clone(outcome.releases),
		Error:       outcome.err,
	}
}

func (r *releaser) resultForFinalizationError(outcome releaseUnitBatchOutcome) *Result {
	if r.core.cfg.Release.PullRequestMode != config.PullRequestModeIndependent {
		return nil
	}

	result := &Result{
		BaseBranch:      r.core.run.baseBranch,
		PullRequestMode: r.core.cfg.Release.PullRequestMode,
		Units:           make([]UnitResult, 0, len(outcome.units)),
		Releases:        slices.Clone(outcome.releases),
	}

	for _, unit := range outcome.units {
		result.Units = append(result.Units, unitResultFromOutcome(unit))
	}

	return result
}

func (r *releaser) replaceResultPlans(result *Result, plans []TargetPlan) {
	byID := make(map[string]TargetPlan, len(plans))
	for _, plan := range plans {
		byID[plan.ID] = plan
	}

	for index, plan := range result.Plans {
		if replacement, exists := byID[plan.ID]; exists {
			result.Plans[index] = replacement
		}
	}
}

func (r *releaser) setLegacyResultFields(result *Result) {
	if len(result.Units) != 1 {
		result.Text = nil
		result.PullRequest = nil

		return
	}

	result.Text = result.Units[0].Text
	result.PullRequest = result.Units[0].PullRequest
}

func (r *releaser) mergeFinalizationOutcomes(result *Result, finalized []releaseUnitOutcome) {
	for _, outcome := range finalized {
		if len(outcome.releases) == 0 && outcome.err == nil {
			continue
		}

		matched := false

		for index := range result.Units {
			if result.Units[index].Unit != outcome.unit {
				continue
			}

			result.Units[index].Releases = append(result.Units[index].Releases, outcome.releases...)
			result.Units[index].Error = errors.Join(result.Units[index].Error, outcome.err)
			matched = true

			break
		}

		if !matched {
			result.Units = append(result.Units, unitResultFromOutcome(outcome))
		}
	}
}
