package release

import (
	"errors"
	"fmt"

	"github.com/monkescience/yeet/internal/forge"
)

type SelectionError struct {
	Target         string
	IncludedBy     string
	Branch         string
	ExpectedBranch string
	Channel        string
	Ref            string
	Problem        string
	cause          error
}

func (e *SelectionError) Error() string { return e.cause.Error() }

func (e *SelectionError) Unwrap() error { return e.cause }

func unknownTargetError(target, includedBy string) error {
	detail := target
	if includedBy != "" {
		detail = fmt.Sprintf("%s (included by %s)", target, includedBy)
	}

	return &SelectionError{
		Target:     target,
		IncludedBy: includedBy,
		cause:      fmt.Errorf("%w: %s", errUnknownTarget, detail),
	}
}

type VersionFileError struct {
	Target string
	Path   string
	cause  error
}

func (e *VersionFileError) Error() string { return e.cause.Error() }

func (e *VersionFileError) Unwrap() error { return e.cause }

type FileRole string

const (
	FileRoleChangelog   FileRole = "changelog"
	FileRoleVersionFile FileRole = "version_file"
)

type SymlinkFileError struct {
	Role       FileRole
	Target     string
	Path       string
	LinkTarget string
	cause      error
}

func (e *SymlinkFileError) Error() string { return e.cause.Error() }

func (e *SymlinkFileError) Unwrap() error { return e.cause }

func symlinkFileError(role FileRole, target string, err error) error {
	symlink, ok := errors.AsType[*forge.FileSymlinkError](err)
	if !ok {
		return nil
	}

	return &SymlinkFileError{
		Role:       role,
		Target:     target,
		Path:       symlink.Path,
		LinkTarget: symlink.Target,
		cause:      err,
	}
}

type CommitOverrideError struct {
	Commit        string
	Problem       string
	MissingMarker string
	cause         error
}

func (e *CommitOverrideError) Error() string { return e.cause.Error() }

func (e *CommitOverrideError) Unwrap() error { return e.cause }

type FileConflictKind string

const (
	FileConflictAcrossUnits          FileConflictKind = "across_units"
	FileConflictIncompatibleVersions FileConflictKind = "incompatible_versions"
	FileConflictChangelogVersion     FileConflictKind = "changelog_version"
)

const (
	FileConflictRemedyAcrossUnits          = "configure separate files or place the targets in one atomic group"
	FileConflictRemedyIncompatibleVersions = "configure separately addressable version files"
	FileConflictRemedyChangelogVersion     = "configure different paths for the changelog and version file"
)

type FileConflictError struct {
	Kind   FileConflictKind
	Units  []string
	Target string
	Path   string
	Hint   string
	cause  error
}

func (e *FileConflictError) Error() string { return e.cause.Error() }

func (e *FileConflictError) Unwrap() error { return e.cause }

func fileConflictError(
	kind FileConflictKind,
	path, target string,
	units []string,
	cause error,
) error {
	return &FileConflictError{
		Kind:   kind,
		Units:  units,
		Target: target,
		Path:   path,
		Hint:   fileConflictRemedy(kind),
		cause:  cause,
	}
}

func fileConflictRemedy(kind FileConflictKind) string {
	switch kind {
	case FileConflictAcrossUnits:
		return FileConflictRemedyAcrossUnits
	case FileConflictIncompatibleVersions:
		return FileConflictRemedyIncompatibleVersions
	case FileConflictChangelogVersion:
		return FileConflictRemedyChangelogVersion
	default:
		return ""
	}
}

func pullRequestReference(pullRequest *forge.PullRequest) string {
	if pullRequest.Reference != "" {
		return pullRequest.Reference
	}

	return fmt.Sprintf("pull request #%d", pullRequest.Number)
}

type PendingReleaseError struct {
	References []string
	URLs       []string
	Unit       string
	Branch     string
	Problem    string
	Hint       string
	Mismatch   *ManifestMismatch
	cause      error
}

func (e *PendingReleaseError) Error() string { return e.cause.Error() }

func (e *PendingReleaseError) Unwrap() error { return e.cause }

type ManifestMismatch struct {
	Field    string
	Expected string
	Actual   string
}

type ManifestError struct {
	Reference string
	Mismatch  *ManifestMismatch
	cause     error
}

func (e *ManifestError) Error() string { return e.cause.Error() }

func (e *ManifestError) Unwrap() error { return e.cause }

func invalidManifestError(pullRequest *forge.PullRequest, cause error) error {
	return &ManifestError{Reference: pullRequestReference(pullRequest), cause: cause}
}

func manifestMismatchError(pullRequest *forge.PullRequest, field, expected, actual string) error {
	return &ManifestError{
		Reference: pullRequestReference(pullRequest),
		Mismatch:  &ManifestMismatch{Field: field, Expected: expected, Actual: actual},
		cause:     fmt.Errorf("%w: %s %q does not match %q", errInvalidReleaseManifest, field, actual, expected),
	}
}

type TagCollisionError struct {
	Target    string
	Tag       string
	CommitSHA string
	Branch    string
	Hint      string
}

func (e *TagCollisionError) Error() string {
	return fmt.Sprintf(
		"next tag %q of target %q already exists on commit %q outside release branch %q",
		e.Tag,
		e.Target,
		e.CommitSHA,
		e.Branch,
	)
}

type ChangelogEntryError struct {
	Tag     string
	Path    string
	Problem string
	cause   error
}

func (e *ChangelogEntryError) Error() string { return e.cause.Error() }

func (e *ChangelogEntryError) Unwrap() error { return e.cause }

type BranchNotFoundError struct {
	Branch    string
	ConfigKey string
	cause     error
}

func (e *BranchNotFoundError) Error() string { return e.cause.Error() }

func (e *BranchNotFoundError) Unwrap() error { return e.cause }

type operationError struct {
	operation string
	cause     error
}

func (e *operationError) Error() string { return e.cause.Error() }

func (e *operationError) Unwrap() error { return e.cause }

func operationFailed(operation string, err error) error {
	if err == nil {
		return nil
	}

	return &operationError{operation: operation, cause: err}
}

func innermostOperation(err error, enclosing string) string {
	for {
		failed, ok := errors.AsType[*operationError](err)
		if !ok {
			return enclosing
		}

		enclosing = failed.operation
		err = failed.cause
	}
}
