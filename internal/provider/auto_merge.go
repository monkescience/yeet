package provider

import (
	"fmt"
	"strings"

	"github.com/monkescience/yeet/internal/forge"
)

func isTrustedMergeState(current mergeState, baseBranch, releaseBranch string) bool {
	expectedBase := strings.TrimSpace(baseBranch)

	return current.SameRepository &&
		strings.TrimSpace(current.BaseBranch) == expectedBase &&
		isExpectedReleaseBranch(current.SourceBranch, expectedBase, releaseBranch)
}

func verifyMergeState(current mergeState, baseBranch, releaseBranch, expectedHeadSHA string) error {
	if !isTrustedMergeState(current, baseBranch, releaseBranch) {
		return &forge.UntrustedReleasePRError{Reference: current.Reference}
	}

	return checkExpectedHead(current, expectedHeadSHA)
}

func checkExpectedHead(current mergeState, expectedHeadSHA string) error {
	expected := strings.TrimSpace(expectedHeadSHA)

	switch {
	case expected == "":
		return fmt.Errorf("%w: pushed commit for %s is unknown", forge.ErrEmptyCommitSHA, current.Reference)
	case current.HeadSHA == "":
		return fmt.Errorf("%w: %s reports no head", forge.ErrEmptyCommitSHA, current.Reference)
	case !strings.EqualFold(current.HeadSHA, expected):
		return blockedMerge(current.Reference, forge.MergeBlockedReasonHead,
			fmt.Sprintf("head is %s, expected %s", current.HeadSHA, expected))
	default:
		return nil
	}
}

func checkAutoMergeCandidate(current mergeState) error {
	switch {
	case !current.IsOpen:
		return blockedMerge(current.Reference, forge.MergeBlockedReasonClosed, "is closed")
	case current.IsDraft:
		return blockedMerge(current.Reference, forge.MergeBlockedReasonDraft, "is draft")
	case current.HasConflicts:
		return blockedMerge(current.Reference, forge.MergeBlockedReasonConflicts, "has conflicts")
	default:
		return nil
	}
}
