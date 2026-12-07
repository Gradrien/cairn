package mux

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// A new worktree has none of the files git ignores: the env and secrets the
// main checkout keeps (.env.local, core/.secrets…). Without them nothing
// starts there (pnpm nh up, the dev server), so they are copied over when
// the worktree is made. Only small config files are copied: ignored folders
// (node_modules, .next) are left out, and a file already there is kept.

// isSecretFile tells whether an ignored file is env or secrets to copy.
func isSecretFile(name string) bool {
	switch name {
	case ".env", ".secrets", ".dev.vars", ".npmrc":
		return true
	}
	return strings.HasPrefix(name, ".env.") || strings.HasSuffix(name, ".env")
}

// SecretFiles lists repo's ignored env and secrets files, relative to repo.
func SecretFiles(repo string) []string {
	out, err := exec.Command("git", "-C", repo, "ls-files", "-z", "--others", "--ignored",
		"--exclude-standard", "--directory", "--no-empty-directory").Output()
	if err != nil {
		return nil
	}
	var files []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" || strings.HasSuffix(p, "/") {
			continue // an ignored folder: node_modules, .next, dist…
		}
		if isSecretFile(filepath.Base(p)) {
			files = append(files, p)
		}
	}
	return files
}

// CopySecrets copies repo's env and secrets files into the worktree at path,
// keeping their mode, and returns the ones copied.
func CopySecrets(repo, path string) ([]string, error) {
	var copied []string
	for _, rel := range SecretFiles(repo) {
		dst := filepath.Join(path, rel)
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if err := copyFile(filepath.Join(repo, rel), dst); err != nil {
			return copied, err
		}
		copied = append(copied, rel)
	}
	return copied, nil
}

func copyFile(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
