package mux

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A read-only folder (pnpm, Go caches) stops git worktree remove halfway
// with "Permission denied"; ClearWorktree finishes the job.
func TestClearWorktreeReadOnly(t *testing.T) {
	root := t.TempDir()
	repo, wt := filepath.Join(root, "repo"), filepath.Join(root, "wt")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(repo, "init", "-q")
	git(repo, "commit", "-q", "--allow-empty", "-m", "init")
	git(repo, "worktree", "add", "-q", "--detach", wt)
	ro := filepath.Join(wt, "node_modules", "x")
	if err := os.MkdirAll(ro, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ro, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { MakeWritable(root) })

	if exec.Command("git", "-C", wt, "worktree", "remove", "--force", wt).Run() == nil {
		t.Skip("this git removes read-only folders by itself")
	}
	if err := ClearWorktree(repo, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree still there: %v", err)
	}
	if wts, _ := gitWorktrees(repo); len(wts) != 1 {
		t.Fatalf("git still lists %d worktrees", len(wts))
	}
	if err := ClearWorktree(repo, repo); err == nil {
		t.Fatal("the main checkout must stay")
	}
}
