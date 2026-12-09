package chantier

import (
	"os"
	"path/filepath"
	"testing"

	"cairn/internal/mux"
	"cairn/internal/tracker"
)

func TestSlug(t *testing.T) {
	got := Slug("Supprimer « Définir comme modèle » et passer automatiquement", 50)
	want := "supprimer-definir-comme-modele-et-passer-automatiq"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if Slug("  --Été!! ", 50) != "ete" {
		t.Fatal(Slug("  --Été!! ", 50))
	}
}

func TestKeyRe(t *testing.T) {
	re := KeyRe("YAK")
	for branch, want := range map[string]string{
		"adrien/yak-788-supprimer":       "yak-788",
		"agent/yak-861-push":             "yak-861",
		"YAK-12":                         "YAK-12",
		"adrien/notyak-1-x":              "",
		"paul/scratch-auth-refresh-loop": "",
	} {
		m := re.FindStringSubmatch(branch)
		got := ""
		if m != nil {
			got = m[1]
		}
		if got != want {
			t.Errorf("%s: got %q want %q", branch, got, want)
		}
	}
}

func TestBuild(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "YAK-788.md"), []byte("---\nphase: plan\nattente: Valider le plan\n---\n- [ ] a\n"), 0o644)
	in := Input{
		ChantiersDir: dir,
		Sources: []Source{{Project: "yak", Key: "YAK", Repo: "/r/Yak-App",
			Issues: []tracker.Issue{
				{ID: "YAK-788", Title: "modèles"},
				{ID: "YAK-861", Title: "504", PullRequests: []tracker.PullRequest{{Number: 1, State: "open"}}},
				{ID: "YAK-900", Title: "nouveau"},
				{ID: "YAK-770", Title: "CRA"},
			},
			Worktrees: []mux.Worktree{
				{Branch: "adrien/yak-770-cra", Path: "/r/Yak-App"},
				{Branch: "adrien/yak-788-modeles", Path: "/r/Yak-App-788", OpenWorkspaceID: "w10"},
			},
		}},
		Snapshot: mux.Snapshot{Agents: []mux.Agent{
			{Kind: "claude", Status: "idle", Cwd: "/r/Yak-App-788/apps", PaneID: "w10:p1", WorkspaceID: "w10"},
			{Kind: "claude", Status: "working", Cwd: "/r/Yak-App", PaneID: "w1:p1", WorkspaceID: "w1", Title: "Tables activity"},
			{Kind: "claude", Status: "blocked", Cwd: "/r/Yak-App", PaneID: "w2:p1", WorkspaceID: "w2", Title: "PR YAK-861 conformité"},
		}},
	}
	list, others := Gather(in)
	by := map[string]*Chantier{}
	for _, c := range list {
		by[c.Key] = c
	}
	if c := by["YAK-788"]; c.Phase != Plan || len(c.Agents) != 1 || c.Waiting() == "" || c.Workspaces[0] != "w10" {
		t.Fatalf("788: %+v", c)
	}
	if c := by["YAK-861"]; c.Phase != Review || len(c.Agents) != 1 || c.Agents[0].Status != "blocked" {
		t.Fatalf("861: %+v", c)
	}
	if by["YAK-900"].Phase != ToPlan {
		t.Fatalf("900: %v", by["YAK-900"].Phase)
	}
	// The main checkout's branch is a chantier, but agents there are not claimed blindly.
	if c := by["YAK-770"]; !c.Main || len(c.Agents) != 0 {
		t.Fatalf("770: %+v", c)
	}
	if len(others) != 1 || others[0].Title != "Tables activity" {
		t.Fatalf("others: %+v", others)
	}
	// Waiting chantiers first.
	if list[0].Waiting() == "" || list[1].Waiting() == "" {
		t.Fatalf("order: %s %s", list[0].Key, list[1].Key)
	}
}

// A tracker can still say "open" for a PR GitHub has merged: GitHub wins.
func TestGitHubStateWins(t *testing.T) {
	is := tracker.Issue{ID: "YAK-1", PullRequests: []tracker.PullRequest{{URL: "u", State: "open"}}}
	list, _ := Gather(Input{Sources: []Source{{Project: "yak", Key: "YAK", Issues: []tracker.Issue{is}}}, GitHubPRs: map[string]string{"u": "MERGED"}})
	if len(list) != 1 || list[0].Phase != Shipped || list[0].OpenPR() != nil {
		t.Fatalf("got %+v", list)
	}
	if is.PullRequests[0].State != "open" {
		t.Fatal("the input issue was modified")
	}
}

// Two projects side by side, one without a tracker: its chantier comes from
// its worktree, its PR from GitHub by branch, its title from its file.
func TestTwoProjects(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "EIDO-3.md"), []byte("---\nticket: EIDO-3\nphase: build\n---\n# EIDO-3 · Export PDF\n"), 0o644)
	list, _ := Gather(Input{ChantiersDir: dir, Sources: []Source{
		{Project: "yak", Key: "YAK", Repo: "/r/Yak-App", Issues: []tracker.Issue{{ID: "YAK-1", Title: "a"}},
			Worktrees: []mux.Worktree{{Branch: "adrien/eido-3-export", Path: "/r/Yak-App-3"}}},
		{Project: "eido", Key: "EIDO", Repo: "/r/eido",
			Worktrees: []mux.Worktree{{Branch: "adrien/eido-3-export", Path: "/r/eido-3"}},
			BranchPRs: map[string][]tracker.PullRequest{"adrien/eido-3-export": {{URL: "new", State: "open"}, {URL: "old", State: "closed"}}}},
	}})
	by := map[string]*Chantier{}
	for _, c := range list {
		by[c.Key] = c
	}
	c := by["EIDO-3"]
	if len(list) != 2 || c == nil || c.Project != "eido" || c.Worktree != "/r/eido-3" || c.Title() != "Export PDF" {
		t.Fatalf("got %+v", c)
	}
	if c.Phase != Build || c.OpenPR() == nil || c.OpenPR().URL != "new" || c.PRs[0].URL != "old" {
		t.Fatalf("PRs: %+v phase %v", c.PRs, c.Phase)
	}
	if !KeyRe("YAK", "EIDO").MatchString("x/eido-3") || KeyRe("YAK").MatchString("x/eido-3") {
		t.Fatal("KeyRe prefixes")
	}
}

func TestForReview(t *testing.T) {
	in := Input{
		ChantiersDir: t.TempDir(),
		Sources: []Source{{Project: "yak", Key: "YAK", Repo: "/r/Yak-App",
			Issues: []tracker.Issue{
				{ID: "YAK-773", PullRequests: []tracker.PullRequest{{URL: "u773", State: "open"}}},
				{ID: "YAK-885", PullRequests: []tracker.PullRequest{{URL: "u885", State: "open"}}},
				{ID: "YAK-831"},
			},
			Worktrees: []mux.Worktree{
				{Branch: "paul/yak-773-contact", Path: "/r/Yak-App"},
				{Branch: "adrien/yak-885-cra", Path: "/r/Yak-App-885"},
			},
			// Only yours: gh pr list --author @me.
			BranchPRs: map[string][]tracker.PullRequest{"adrien/yak-885-cra": {{URL: "u885", State: "open"}}},
		}},
	}
	list, _ := Gather(in)
	got := map[string]bool{}
	for _, c := range list {
		got[c.Key] = c.ForReview
	}
	if !got["YAK-773"] || got["YAK-885"] || got["YAK-831"] {
		t.Fatalf("only someone else's PR is a review: %v", got)
	}
	// GitHub unread: nothing is called a review.
	in.Sources[0].BranchPRs = nil
	list, _ = Gather(in)
	for _, c := range list {
		if c.ForReview {
			t.Fatalf("%s called a review without GitHub", c.Key)
		}
	}
}

func TestReviewKey(t *testing.T) {
	if k := ReviewKey("YAK", 120, "louis/yak-912-mail-sync", "x"); k != "YAK-912" {
		t.Fatalf("branch key %q", k)
	}
	if k := ReviewKey("YAK", 120, "louis/mail-sync", "YAK-77 : sync"); k != "YAK-77" {
		t.Fatalf("title key %q", k)
	}
	if k := ReviewKey("YAK", 120, "louis/mail-sync", "sync"); k != "YAK-PR120" || !IsReviewKey(k) {
		t.Fatalf("pr key %q", k)
	}
	if m := KeyRe("YAK").FindStringSubmatch("cairn-review/yak-pr120"); m == nil || m[1] != "yak-pr120" {
		t.Fatalf("KeyRe on review branch: %v", m)
	}
	if IsReviewKey("YAK-912") {
		t.Fatal("YAK-912 is a ticket")
	}
}

// A review started from cairn is someone else's PR, whatever the tracker knows.
func TestGatherReviewFromState(t *testing.T) {
	dir := t.TempDir()
	body := "---\nticket: YAK-PR120\nphase: review\nrelecture: https://github.com/o/r/pull/120\n---\n# YAK-PR120 · sync\n"
	if err := os.WriteFile(filepath.Join(dir, "YAK-PR120.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	list, _ := Gather(Input{ChantiersDir: dir, Sources: []Source{{Project: "yak", Key: "YAK", Repo: "/r",
		Worktrees: []mux.Worktree{{Path: "/r-review-120", Branch: "cairn-review/yak-pr120", IsLinked: true}},
		BranchPRs: map[string][]tracker.PullRequest{}}}})
	if len(list) != 1 {
		t.Fatalf("%d chantiers", len(list))
	}
	c := list[0]
	if c.Key != "YAK-PR120" || !c.ForReview || c.Phase != Review || len(c.PRs) != 1 || c.PRs[0].Number != 120 {
		t.Fatalf("%+v", c)
	}
	list, _ = Gather(Input{ChantiersDir: dir, Sources: []Source{{Project: "yak", Key: "YAK", Repo: "/r",
		Worktrees: []mux.Worktree{{Path: "/r-review-120", Branch: "cairn-review/yak-pr120", IsLinked: true}}}},
		GitHubPRs: map[string]string{"https://github.com/o/r/pull/120": "MERGED"}})
	if list[0].Phase != Shipped {
		t.Fatalf("merged PR: phase %v", list[0].Phase)
	}
}

// A pull request closed without merging ships nothing: the ticket goes back
// in progress. A merged one ships it.
func TestClosedPRIsNotShipped(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "YAK-1.md"), []byte("---\nphase: review\n---\n"), 0o644)
	closed := []tracker.PullRequest{{URL: "u1", Number: 1, State: "closed"}}
	in := Input{ChantiersDir: dir, Sources: []Source{{Project: "yak", Key: "YAK", Repo: "/r/Yak",
		Issues: []tracker.Issue{
			{ID: "YAK-1", Title: "fermée", PullRequests: closed},
			{ID: "YAK-2", Title: "fermée, sans plan", PullRequests: closed},
			{ID: "YAK-3", Title: "mergée", PullRequests: []tracker.PullRequest{{URL: "u3", State: "closed"}, {URL: "u4", State: "merged"}}},
		},
		Worktrees: []mux.Worktree{{Branch: "adrien/yak-2-x", Path: "/r/Yak-2"}},
	}}}
	list, _ := Gather(in)
	by := map[string]Phase{}
	for _, c := range list {
		by[c.Key] = c.Phase
	}
	if by["YAK-1"] != Build || by["YAK-2"] != Build || by["YAK-3"] != Shipped {
		t.Fatalf("got %v", by)
	}
}

// statut: set by hand wins over what cairn derives.
func TestManualStatut(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "YAK-1.md"), []byte("---\nphase: build\nstatut: livré\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "YAK-2.md"), []byte("---\nstatut: build\n---\n"), 0o644)
	in := Input{ChantiersDir: dir, Sources: []Source{{Project: "yak", Key: "YAK", Repo: "/r/Yak",
		Issues: []tracker.Issue{
			{ID: "YAK-1", Title: "a"},
			{ID: "YAK-2", Title: "b", PullRequests: []tracker.PullRequest{{URL: "u", State: "merged"}}},
		},
	}}}
	list, _ := Gather(in)
	for _, c := range list {
		want := map[string]Phase{"YAK-1": Shipped, "YAK-2": Build}[c.Key]
		if c.Phase != want || !c.Manual {
			t.Fatalf("%s: %v manual=%v", c.Key, c.Phase, c.Manual)
		}
	}
}

// A pull request someone else opened (a bot) on a ticket assigned to you is
// yours to carry on, not a review.
func TestAssignedTicketIsNotAReview(t *testing.T) {
	bot := []tracker.PullRequest{{URL: "https://github.com/o/r/pull/9", Number: 9, State: "open", Branch: "bauer/yak-5"}}
	in := Input{ChantiersDir: t.TempDir(), Sources: []Source{{Project: "yak", Key: "YAK", Repo: "/r/Yak",
		Issues: []tracker.Issue{
			{ID: "YAK-5", Title: "à moi", Assigned: true, Mine: true, PullRequests: bot},
			{ID: "YAK-6", Title: "à un autre", Assigned: true, PullRequests: []tracker.PullRequest{{URL: "https://github.com/o/r/pull/10", Number: 10, State: "open"}}},
		},
		BranchPRs: map[string][]tracker.PullRequest{},
	}}}
	list, _ := Gather(in)
	for _, c := range list {
		if want := c.Key == "YAK-6"; c.ForReview != want {
			t.Fatalf("%s: ForReview=%v", c.Key, c.ForReview)
		}
	}
}
