package provider

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"

	"github.com/google/go-github/v93/github"
	"github.com/monkescience/yeet/internal/forge"
)

const gitHubRegularFileMode = "100644"

func (g *GitHub) GetFile(ctx context.Context, branch, path string) (string, error) {
	g.logger.DebugContext(ctx, "reading file",
		slog.String("path", path),
		slog.String("ref", branch),
	)

	content, _, resp, err := g.client.Repositories.GetContents(
		ctx,
		g.repo.Owner,
		g.repo.Name,
		path,
		&github.RepositoryContentGetOptions{Ref: branch},
	)
	if err != nil {
		if isGitHubNotFound(err) {
			g.logger.DebugContext(ctx, "file not found",
				slog.String("path", path),
				slog.String("ref", branch),
				slog.Int("status", resp.StatusCode),
			)

			return "", forge.ErrFileNotFound
		}

		return "", fmt.Errorf("get file %s on branch %s: %w", path, branch, err)
	}

	if content == nil {
		return "", fmt.Errorf("%w: %s", forge.ErrFileNotFound, path)
	}

	sha := strings.TrimSpace(content.GetSHA())
	if strings.EqualFold(content.GetEncoding(), "none") && sha != "" {
		return g.getFileBlob(ctx, branch, path, sha)
	}

	decoded, err := content.GetContent()
	if err != nil {
		return "", fmt.Errorf("decode file %s on branch %s: %w", path, branch, err)
	}

	return decoded, nil
}

func (g *GitHub) getFileBlob(ctx context.Context, branch, path, sha string) (string, error) {
	g.logger.DebugContext(ctx, "reading large file blob",
		slog.String("path", path),
		slog.String("ref", branch),
		slog.String("sha", sha),
	)

	blob, _, err := g.client.Git.GetBlobRaw(ctx, g.repo.Owner, g.repo.Name, url.PathEscape(sha))
	if err != nil {
		return "", fmt.Errorf("get file blob %s (%s) on branch %s: %w", path, sha, branch, err)
	}

	return string(blob), nil
}

func (g *GitHub) UpdateFiles(
	ctx context.Context,
	branch, base string,
	files map[string]forge.FileUpdate,
	message string,
) (string, error) {
	g.logger.DebugContext(ctx, "updating files",
		slog.String("branch", branch),
		slog.String("base", base),
		slog.Int("files", len(files)),
		slog.Bool("reset_to_base", true),
	)

	baseCommit, err := g.baseBranchCommit(ctx, base)
	if err != nil {
		return "", err
	}

	tree, err := g.createTreeForFiles(ctx, baseCommit.GetTree().GetSHA(), files)
	if err != nil {
		return "", fmt.Errorf("create tree for branch %s: %w", branch, err)
	}

	newCommit, err := g.createCommitFromBase(ctx, baseCommit, tree, message)
	if err != nil {
		return "", fmt.Errorf("create commit for branch %s: %w", branch, err)
	}

	err = g.upsertBranchRef(ctx, branch, newCommit.GetSHA())
	if err != nil {
		return "", err
	}

	g.logger.DebugContext(ctx, "updated files",
		slog.String("branch", branch),
		slog.String("commit_sha", newCommit.GetSHA()),
	)

	return newCommit.GetSHA(), nil
}

func (g *GitHub) baseBranchCommit(ctx context.Context, base string) (*github.Commit, error) {
	baseRef, _, err := g.client.Git.GetRef(ctx, g.repo.Owner, g.repo.Name, "refs/heads/"+base)
	if err != nil {
		return nil, fmt.Errorf("get base ref %s: %w", base, err)
	}

	baseSHA := baseRef.GetObject().GetSHA()

	baseCommit, _, err := g.client.Git.GetCommit(ctx, g.repo.Owner, g.repo.Name, baseSHA)
	if err != nil {
		return nil, fmt.Errorf("get base commit %s: %w", baseSHA, err)
	}

	return baseCommit, nil
}

func (g *GitHub) createTreeForFiles(
	ctx context.Context,
	baseTreeSHA string,
	files map[string]forge.FileUpdate,
) (*github.Tree, error) {
	existingModes, err := g.existingFileModes(ctx, baseTreeSHA, files)
	if err != nil {
		return nil, err
	}

	entries := make([]*github.TreeEntry, 0, len(files))

	for path, update := range files {
		mode := gitHubRegularFileMode
		if update.Exists {
			mode = existingModes[path]
		}

		entries = append(entries, &github.TreeEntry{
			Path:    new(path),
			Mode:    new(mode),
			Type:    new("blob"),
			Content: new(update.Content),
		})
	}

	slices.SortFunc(entries, func(a, b *github.TreeEntry) int {
		return cmp.Compare(a.GetPath(), b.GetPath())
	})

	tree, _, err := g.client.Git.CreateTree(ctx, g.repo.Owner, g.repo.Name, baseTreeSHA, entries)
	if err != nil {
		return nil, fmt.Errorf("create tree: %w", err)
	}

	return tree, nil
}

func (g *GitHub) existingFileModes(
	ctx context.Context,
	baseTreeSHA string,
	files map[string]forge.FileUpdate,
) (map[string]string, error) {
	existingPaths := make([]string, 0, len(files))
	for path, update := range files {
		if update.Exists {
			existingPaths = append(existingPaths, path)
		}
	}

	if len(existingPaths) == 0 {
		return map[string]string{}, nil
	}

	slices.Sort(existingPaths)

	baseTree, _, err := g.client.Git.GetTree(ctx, g.repo.Owner, g.repo.Name, baseTreeSHA, true)
	if err != nil {
		return nil, fmt.Errorf("get base tree %s: %w", baseTreeSHA, err)
	}

	if baseTree.GetTruncated() {
		return g.existingFileModesByPath(ctx, baseTreeSHA, existingPaths)
	}

	modes := make(map[string]string, len(existingPaths))

	for _, entry := range baseTree.GetEntries() {
		update, requested := files[entry.GetPath()]
		if requested && update.Exists {
			modes[entry.GetPath()] = entry.GetMode()
		}
	}

	for _, path := range existingPaths {
		if modes[path] == "" {
			return nil, fmt.Errorf("find mode for existing file %s: %w", path, forge.ErrFileNotFound)
		}
	}

	return modes, nil
}

func (g *GitHub) existingFileModesByPath(
	ctx context.Context,
	baseTreeSHA string,
	existingPaths []string,
) (map[string]string, error) {
	trees := make(map[string]*github.Tree)
	modes := make(map[string]string, len(existingPaths))

	for _, path := range existingPaths {
		treeSHA := baseTreeSHA
		components := strings.Split(path, "/")

		for index, component := range components {
			tree, ok := trees[treeSHA]
			if !ok {
				var err error

				tree, _, err = g.client.Git.GetTree(ctx, g.repo.Owner, g.repo.Name, treeSHA, false)
				if err != nil {
					return nil, fmt.Errorf("get tree %s for existing file %s: %w", treeSHA, path, err)
				}

				trees[treeSHA] = tree
			}

			entryIndex := slices.IndexFunc(tree.GetEntries(), func(entry *github.TreeEntry) bool {
				return entry.GetPath() == component
			})
			if entryIndex == -1 {
				return nil, fmt.Errorf("find mode for existing file %s: %w", path, forge.ErrFileNotFound)
			}

			entry := tree.GetEntries()[entryIndex]
			if index == len(components)-1 {
				modes[path] = entry.GetMode()

				break
			}

			treeSHA = entry.GetSHA()
		}
	}

	return modes, nil
}

func (g *GitHub) createCommitFromBase(
	ctx context.Context,
	baseCommit *github.Commit,
	tree *github.Tree,
	message string,
) (*github.Commit, error) {
	commitMessage := message

	newCommit, _, err := g.client.Git.CreateCommit(ctx, g.repo.Owner, g.repo.Name, github.Commit{
		Message: &commitMessage,
		Tree:    &github.Tree{SHA: tree.SHA},
		Parents: []*github.Commit{{SHA: baseCommit.SHA}},
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("create commit: %w", err)
	}

	return newCommit, nil
}

func (g *GitHub) upsertBranchRef(ctx context.Context, branch, sha string) error {
	if sha == "" {
		return fmt.Errorf("%w: branch %q", forge.ErrEmptyCommitSHA, branch)
	}

	refName := "refs/heads/" + branch
	createRef := github.CreateRef{
		Ref: refName,
		SHA: sha,
	}

	_, _, err := g.client.Git.GetRef(ctx, g.repo.Owner, g.repo.Name, refName)
	if err != nil {
		if isGitHubNotFound(err) {
			_, _, err = g.client.Git.CreateRef(ctx, g.repo.Owner, g.repo.Name, createRef)
			if err != nil {
				return fmt.Errorf("create branch %s: %w", branch, err)
			}

			return nil
		}

		return fmt.Errorf("get ref %s: %w", branch, err)
	}

	_, _, err = g.client.Git.UpdateRef(ctx, g.repo.Owner, g.repo.Name, refName, github.UpdateRef{
		SHA:   sha,
		Force: new(true),
	})
	if err != nil {
		return fmt.Errorf("force update branch %s: %w", branch, err)
	}

	return nil
}
