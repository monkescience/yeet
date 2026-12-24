package release

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/monkescience/yeet/internal/commit"
	"github.com/monkescience/yeet/internal/config"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
)

const (
	releaseManifestMarkerPrefix = "<!-- yeet-release-manifest"
	releaseManifestMarkerSuffix = "-->"
)

const (
	manifestFieldBranch  = "branch"
	manifestFieldUnit    = "unit"
	manifestFieldTargets = "targets"
)

type releaseManifest struct {
	Unit              string                  `json:"unit,omitempty"`
	BaseBranch        string                  `json:"base_branch"`
	Channel           string                  `json:"channel,omitempty"`
	Prerelease        bool                    `json:"prerelease,omitzero"`
	ConfiguredTargets []releaseManifestTarget `json:"configured_targets,omitempty"`
	Targets           []releaseManifestEntry  `json:"targets"`
}

type releaseManifestTarget struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type releaseManifestEntry struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Tag           string `json:"tag"`
	ChangelogFile string `json:"changelog_file"`
}

var errInvalidReleaseManifest = errors.New("invalid release manifest")

var releaseManifestMarkerOpenRE = regexp.MustCompile(`<!--\s*yeet-release-manifest\b\s*`)

func releaseRefForPullRequest(pullRequest *forge.PullRequest) (string, error) {
	mergeCommitSHA := strings.TrimSpace(pullRequest.MergeCommitSHA)
	if mergeCommitSHA == "" {
		return "", fmt.Errorf("merged release pull request #%d: %w", pullRequest.Number, forge.ErrEmptyCommitSHA)
	}

	return mergeCommitSHA, nil
}

func releaseManifestForPlans(baseBranch string, plans []TargetPlan, unitID string) releaseManifest {
	manifest := releaseManifest{
		BaseBranch: baseBranch,
		Targets:    make([]releaseManifestEntry, 0, len(plans)),
	}
	if unitID != combinedReleaseUnitID {
		manifest.Unit = strings.TrimSpace(unitID)
	}

	for _, plan := range plans {
		manifest.Targets = append(manifest.Targets, releaseManifestEntry{
			ID:            plan.ID,
			Type:          string(plan.Type),
			Tag:           plan.NextTag,
			ChangelogFile: plan.ChangelogFile,
		})
	}

	return manifest
}

func releaseManifestMarker(manifest releaseManifest) (string, error) {
	if len(manifest.Targets) == 0 {
		return "", nil
	}

	manifestData, err := json.Marshal(manifest)
	if err != nil {
		return "", fmt.Errorf("marshal release manifest: %w", err)
	}

	return fmt.Sprintf("%s\n%s\n%s", releaseManifestMarkerPrefix, string(manifestData), releaseManifestMarkerSuffix), nil
}

func releaseManifestFromPullRequest(pullRequest *forge.PullRequest) (releaseManifest, error) {
	manifest, ok, err := releaseManifestFromBody(pullRequest.Body)
	if !ok && err == nil {
		err = fmt.Errorf(
			"%w: missing manifest marker in %s",
			errInvalidReleaseManifest,
			pullRequestReference(pullRequest),
		)
	}

	if err != nil {
		return releaseManifest{}, invalidManifestError(pullRequest, err)
	}

	return manifest, nil
}

func releaseManifestFromBody(body string) (releaseManifest, bool, error) {
	markers := releaseManifestMarkers(body)
	if len(markers) == 0 {
		return releaseManifest{}, false, nil
	}

	if len(markers) > 1 {
		return releaseManifest{}, true, fmt.Errorf("%w: multiple manifest markers in body", errInvalidReleaseManifest)
	}

	manifestStart := markers[0][1]

	end := strings.Index(body[manifestStart:], releaseManifestMarkerSuffix)
	if end == -1 {
		return releaseManifest{}, true, errInvalidReleaseManifest
	}

	manifestBody := strings.TrimSpace(body[manifestStart : manifestStart+end])
	if manifestBody == "" {
		return releaseManifest{}, true, errInvalidReleaseManifest
	}

	var manifest releaseManifest

	err := json.Unmarshal([]byte(manifestBody), &manifest)
	if err != nil {
		return releaseManifest{}, true, fmt.Errorf("parse release manifest: %w", err)
	}

	if len(manifest.Targets) == 0 {
		return releaseManifest{}, true, errInvalidReleaseManifest
	}

	return manifest, true, nil
}

func releaseManifestMarkers(body string) [][]int {
	markers := releaseManifestMarkerOpenRE.FindAllStringIndex(body, -1)
	if len(markers) == 0 {
		return nil
	}

	root := parser.New().Parse([]byte(body))
	unclosed := commit.UnclosedBlockOffsets(body)

	_ = ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		var indices []text.Index

		switch node := node.(type) {
		case *ast.CodeBlock:
			if node.Parent() == root && slices.Contains(unclosed, node.Pos()) {
				return ast.WalkSkipChildren, nil
			}

			for _, segment := range node.Value.Segments() {
				indices = append(indices, text.Index{Start: segment.Start, Stop: segment.Stop})
			}
		case *ast.CodeSpan:
			indices = node.Value.Indices()
		default:
			return ast.WalkContinue, nil
		}

		markers = slices.DeleteFunc(markers, func(marker []int) bool {
			return slices.ContainsFunc(indices, func(index text.Index) bool {
				return index.Start <= marker[0] && marker[0] < index.Stop
			})
		})

		return ast.WalkSkipChildren, nil
	})

	return markers
}

func (c *releaseCore) validateReleaseManifest(
	pullRequest *forge.PullRequest,
	manifest releaseManifest,
	unit releaseUnit,
) (releaseManifest, error) {
	err := c.validateReleaseManifestContext(pullRequest, manifest, unit.ReleaseBranch, unit.ID)
	if err != nil {
		return releaseManifest{}, err
	}

	validatedTargets := make([]releaseManifestEntry, len(manifest.Targets))
	seenTargets := make(map[string]struct{}, len(manifest.Targets))

	for index, entry := range manifest.Targets {
		changelogFile, entryErr := c.validateReleaseManifestEntry(pullRequest, entry, seenTargets)
		if entryErr != nil {
			return releaseManifest{}, entryErr
		}

		entry.ChangelogFile = changelogFile
		validatedTargets[index] = entry
	}

	manifest.Targets = validatedTargets

	expectedUnit := unit
	expectedUnit.Plans = c.configuredUnitPlans(expectedUnit.ID)

	err = validateManifestUnitTargets(pullRequest, manifest.ConfiguredTargets, manifest.Targets, expectedUnit)
	if err != nil {
		return releaseManifest{}, err
	}

	return manifest, nil
}

func (c *releaseCore) validateReleaseManifestContext(
	pullRequest *forge.PullRequest,
	manifest releaseManifest,
	expectedBranch, expectedUnitID string,
) error {
	if pullRequest == nil {
		return fmt.Errorf("%w: missing pull request", errInvalidReleaseManifest)
	}

	manifestUnitID := strings.TrimSpace(manifest.Unit)
	if manifestUnitID == "" {
		manifestUnitID = combinedReleaseUnitID
	}

	for _, field := range []struct {
		name     string
		expected string
		actual   string
	}{
		{manifestFieldBranch, expectedBranch, strings.TrimSpace(pullRequest.Branch)},
		{manifestFieldUnit, expectedUnitID, manifestUnitID},
		{"base_branch", c.run.baseBranch, strings.TrimSpace(manifest.BaseBranch)},
		{"channel", c.run.channelName, strings.TrimSpace(manifest.Channel)},
		{"prerelease", strconv.FormatBool(c.run.isPrerelease()), strconv.FormatBool(manifest.Prerelease)},
	} {
		if field.actual != field.expected {
			return manifestMismatchError(pullRequest, field.name, field.expected, field.actual)
		}
	}

	return nil
}

func validateManifestUnitTargets(
	pullRequest *forge.PullRequest,
	configuredTargets []releaseManifestTarget,
	entries []releaseManifestEntry,
	unit releaseUnit,
) error {
	if unit.ID == combinedReleaseUnitID {
		return nil
	}

	allowed := make(map[string]string, len(unit.Plans))
	for _, plan := range unit.Plans {
		allowed[plan.ID] = string(plan.Type)
	}

	configured := make(map[string]string, len(configuredTargets))
	for _, target := range configuredTargets {
		configured[strings.TrimSpace(target.ID)] = strings.TrimSpace(target.Type)
	}

	if !maps.Equal(configured, allowed) {
		return manifestMismatchError(
			pullRequest, "configured_targets", describeManifestTargets(allowed), describeManifestTargets(configured))
	}

	for _, entry := range entries {
		targetID := strings.TrimSpace(entry.ID)
		if _, exists := allowed[targetID]; !exists {
			return manifestMismatchError(
				pullRequest, manifestFieldTargets, strings.Join(slices.Sorted(maps.Keys(allowed)), ", "), targetID)
		}
	}

	return nil
}

func describeManifestTargets(types map[string]string) string {
	targets := make([]string, 0, len(types))
	for _, targetID := range slices.Sorted(maps.Keys(types)) {
		targets = append(targets, targetID+" ("+types[targetID]+")")
	}

	return strings.Join(targets, ", ")
}

func (c *releaseCore) validateReleaseManifestEntry(
	pullRequest *forge.PullRequest,
	entry releaseManifestEntry,
	seenTargets map[string]struct{},
) (string, error) {
	targetID := strings.TrimSpace(entry.ID)
	if _, exists := seenTargets[targetID]; exists {
		return "", invalidManifestError(pullRequest,
			fmt.Errorf("%w: duplicate target %q", errInvalidReleaseManifest, targetID))
	}

	target, exists := c.targets[targetID]
	if !exists {
		return "", manifestMismatchError(
			pullRequest, manifestFieldTargets, strings.Join(slices.Sorted(maps.Keys(c.targets)), ", "), targetID)
	}

	seenTargets[targetID] = struct{}{}
	field := manifestFieldTargets + "." + targetID

	if targetType := strings.TrimSpace(entry.Type); targetType != string(target.Type) {
		return "", manifestMismatchError(pullRequest, field+".type", string(target.Type), targetType)
	}

	manifestChangelogFile, err := config.NormalizeRepoFilePath(entry.ChangelogFile)
	if err != nil || manifestChangelogFile != target.Changelog.File {
		return "", manifestMismatchError(
			pullRequest, field+".changelog_file", target.Changelog.File, entry.ChangelogFile)
	}

	_, err = c.strategies[target.ID].Current(entry.Tag)
	if err != nil || !strings.HasPrefix(entry.Tag, target.TagPrefix) {
		return "", manifestMismatchError(pullRequest, field+".tag", target.TagPrefix+"<version>", entry.Tag)
	}

	return manifestChangelogFile, nil
}
