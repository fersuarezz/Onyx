package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const fixLabel = "ai-fix"
const responseFile = "response.json"

var root = "."
var repoDir = filepath.Join(root, "repo")
var outDir = filepath.Join(root, "out")
var memoryFile = filepath.Join(root, "memory.md")

func run(ctx context.Context, dir string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out), nil
}

func CloneDev(ctx context.Context) error {
	err := os.RemoveAll(repoDir)
	if err != nil {
		return err
	}
	_, err = run(ctx, root, "git", "clone", "--branch", "dev", cfg.RepoURL, "repo")
	return err
}

func OpenNewPr(ctx context.Context, pr NewPr, commitMessage string) (string, error) {
	branch := "ai/" + pr.BranchName

	_, err := run(ctx, repoDir, "git", "switch", "-c", branch)
	if err != nil {
		return "", err
	}

	err = CommitAndPush(ctx, commitMessage)
	if err != nil {
		return "", err
	}

	out, err := run(ctx, repoDir, "gh", "pr", "create", "--base", "dev", "--head", branch, "--title", "[AI] "+pr.Title, "--body", pr.Description)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func DiffLength(ctx context.Context) (int, error) {
	_, err := run(ctx, repoDir, "git", "add", "--intent-to-add", ".") // Track git untracked files
	if err != nil {
		return 0, err
	}

	out, err := run(ctx, repoDir, "git", "diff")
	if err != nil {
		return 0, err
	}
	return strings.Count(out, "\n"), nil
}

func CommitAndPush(ctx context.Context, message string) error {
	steps := [][]string{
		{"git", "add", "."},
		{"git", "commit", "-m", message},
		{"git", "push", "-u", "origin", "HEAD"},
	}

	for _, s := range steps {
		_, err := run(ctx, repoDir, s[0], s[1:]...)
		if err != nil {
			return err
		}
	}
	return nil
}

func Reset(ctx context.Context) error {
	_, err := run(ctx, repoDir, "git", "reset", "--hard")
	if err != nil {
		return err
	}
	_, err = run(ctx, repoDir, "git", "clean", "-fd")
	if err != nil {
		return err
	}

	err = os.RemoveAll(outDir)
	if err != nil {
		return err
	}
	err = os.MkdirAll(outDir, 0o755)
	if err != nil {
		return err
	}

	// Ensures memory.md exists
	_, err = os.Stat(memoryFile)
	if errors.Is(err, fs.ErrNotExist) {
		return os.WriteFile(memoryFile, nil, 0o644)
	}
	return err
}

func SwitchToBranch(ctx context.Context, branch string) error {
	_, err := run(ctx, repoDir, "git", "switch", branch)
	return err
}

func RemoveFixLabel(ctx context.Context, pr Pr) error {
	_, err := run(ctx, repoDir, "gh", "pr", "edit", strconv.Itoa(pr.Number), "--remove-label", fixLabel)
	return err
}

func CommentOnPr(ctx context.Context, pr Pr, body string) error {
	_, err := run(ctx, repoDir, "gh", "pr", "comment", strconv.Itoa(pr.Number), "--body", body)
	return err
}

func ListPrs(ctx context.Context) ([]Pr, error) {
	out, err := run(ctx, repoDir, "gh", "pr", "list",
		"--state", "open",
		"--label", fixLabel,
		"--json", "number,title,body,headRefName,comments",
		"--jq", "[.[] | {number, title, body, headRefName, comments: [.comments[] | {author: .author.login, body}]}]",
	)
	if err != nil {
		return nil, err
	}

	var prs []Pr
	err = json.Unmarshal([]byte(out), &prs)
	if err != nil {
		return nil, fmt.Errorf("parse gh pr list: %w", err)
	}

	// Filter trusted authors
	for i := range prs {
		prs[i].Comments = slices.DeleteFunc(prs[i].Comments, func(c PrComment) bool {
			return !slices.Contains(cfg.AllowedAuthors, c.Author)
		})
	}
	return prs, nil
}

func ListAiPrs(ctx context.Context) ([]Pr, error) {
	out, err := run(ctx, repoDir, "gh", "pr", "list",
		"--state", "open",
		"--limit", "100",
		"--json", "number,title,body,headRefName",
		"--jq", `[.[] | select(.headRefName | startswith("ai/"))]`,
	)
	if err != nil {
		return nil, err
	}

	var prs []Pr
	err = json.Unmarshal([]byte(out), &prs)
	if err != nil {
		return nil, fmt.Errorf("parse gh pr list: %w", err)
	}
	return prs, nil
}

func CheckForbidden(ctx context.Context, forbidden []string) (bool, error) {
	_, err := run(ctx, repoDir, "git", "add", "--intent-to-add", ".")
	if err != nil {
		return false, err
	}

	out, err := run(ctx, repoDir, "git", "diff", "--name-only", "--no-renames", "-z")
	if err != nil {
		return false, err
	}

	for _, path := range strings.Split(out, "\x00") {
		for _, f := range forbidden {
			if path == f || strings.HasPrefix(path, f+"/") {
				return true, nil
			}
		}
	}
	return false, nil
}

func ReadResponse(resp Response) error {
	data, err := os.ReadFile(filepath.Join(outDir, responseFile))
	if err != nil {
		return fmt.Errorf("read %s: %w", responseFile, err)
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	err = dec.Decode(resp)
	if err != nil {
		return fmt.Errorf("parse %s: %w", responseFile, err)
	}
	return nil
}

func UpdateMemory(memory string) error {
	file, err := os.Create(memoryFile)
	if err != nil {
		return fmt.Errorf("create %s: %w", memoryFile, err)
	}
	defer file.Close()

	_, err = file.WriteString(memory)
	if err != nil {
		return fmt.Errorf("write %s: %w", memoryFile, err)
	}

	return file.Close()
}
