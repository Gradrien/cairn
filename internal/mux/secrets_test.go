package mux

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestCopySecrets(t *testing.T) {
	repo, wt := t.TempDir(), t.TempDir()
	write := func(dir, rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %s", out)
	}
	write(repo, ".gitignore", ".env*\n.secrets\nnode_modules/\nnext-env.d.ts\n")
	write(repo, "apps/web/.env.local", "A=1")
	write(repo, "core/.secrets", "S=1")
	write(repo, "core/.env.development", "D=1")
	write(repo, "next-env.d.ts", "x")
	write(repo, "node_modules/pkg/.env", "no")
	write(repo, "README.md", "tracked")
	write(repo, "apps/web/page.tsx", "tracked")
	write(repo, "core/config.toml", "tracked")
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write(wt, "core/.secrets", "kept")

	got, err := CopySecrets(repo, wt)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	if want := []string{"apps/web/.env.local", "core/.env.development"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("copied %v, want %v", got, want)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, "core/.secrets")); string(b) != "kept" {
		t.Errorf("an existing file was overwritten: %q", b)
	}
	if info, err := os.Stat(filepath.Join(wt, "apps/web/.env.local")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode not kept: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(wt, "node_modules")); err == nil {
		t.Error("an ignored folder was copied")
	}
}
