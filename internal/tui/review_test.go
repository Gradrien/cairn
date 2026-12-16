package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"cairn/internal/chantier"
	"cairn/internal/config"
	"cairn/internal/progress"
	"cairn/internal/state"
	"cairn/internal/tracker"
)

func TestReviewManualTests(t *testing.T) {
	t.Setenv("CAIRN_HOME", t.TempDir())
	m := fixture(t, 160, 45)
	c := &chantier.Chantier{Key: "YAK-773", Phase: chantier.Review, Worktree: t.TempDir(), Branch: "paul/yak-773", ForReview: true,
		Issue: &tracker.Issue{ID: "YAK-773", Title: "Supprimer un contact client"},
		PRs:   []tracker.PullRequest{{Number: 3377, State: "open", URL: "https://github.com/o/r/pull/3377"}}}
	m.chantiers = append(m.chantiers, c)
	m.prs["YAK-773"] = progress.PR{URL: c.PRs[0].URL, State: "OPEN"}
	m.rebuildOrder()
	m = selectKey(t, m, "YAK-773")

	// No plan of yours: the card and the section offer to list the tests.
	if cd := m.cardFor(c); cd == nil || !strings.Contains(cd.title, "quoi tester à la main") || cd.actions[0].key != "m" {
		t.Fatalf("card: %+v", cd)
	}
	d := m.detailLayout(m.detailWidth())
	if !hasTarget(d.targets, "reviewtests") {
		t.Fatalf("no link to list the tests:\n%s", ansi.Strip(strings.Join(d.lines, "\n")))
	}
	for _, b := range m.chantierButtons(c) {
		if b.key == "a" {
			t.Error("a review is never yours to push")
		}
	}

	var gotDir, gotPrompt string
	oldPR, oldAsk := prForReview, ask
	t.Cleanup(func() { prForReview, ask = oldPR, oldAsk })
	prForReview = func(dir, url string) (string, string, error) {
		return "Supprime un contact depuis sa fiche.", "+ <button>Supprimer</button>", nil
	}
	ask = func(dir, prompt string) (string, error) {
		gotDir, gotPrompt = dir, prompt
		return "```markdown\n## Tester à la main\nLance `pnpm dev`, ouvre /clients.\n\n" +
			"- [ ] Clique sur « Supprimer » d'un contact → il disparaît de la liste\n" +
			"- [ ] Recharge la page → il n'est pas revenu\n```", nil
	}
	nm, cmd := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("m")})
	m = nm.(Model)
	if cmd == nil || m.reviewTestsButton(c).enabled {
		t.Fatal("m starts one draft, and only one")
	}
	nm, _ = m.Update(cmd())
	m = nm.(Model)
	if gotDir != c.Worktree || !strings.Contains(gotPrompt, "qu'il n'a pas écrite") || !strings.Contains(gotPrompt, "<button>Supprimer</button>") {
		t.Errorf("agent ran in %q with:\n%s", gotDir, gotPrompt)
	}
	path := state.PathFor(config.ChantiersDir(), "YAK-773")
	s, err := state.Load(path)
	if err != nil || s == nil {
		t.Fatalf("plan: %v %v", s, err)
	}
	if s.Phase != "review" || len(s.ManualSteps) != 2 || len(s.ManualSetup) != 1 || strings.Contains(s.String(), "```") {
		t.Fatalf("plan written:\n%s", s.String())
	}
	c.State = s // the refresh reloads it
	if !m.reviewTestsButton(c).enabled || m.reviewTestsButton(c).label != "Refaire les tests" {
		t.Error("the draft is over: it can be redone")
	}

	// A step that fails keeps what you saw under it, no agent involved.
	nm, _ = m.detailClick("manual:1")
	nm, _ = nm.(Model).detailClick("manual-ko:1")
	m = nm.(Model)
	m.manualText = "le contact est revenu"
	nm, _ = m.keepManualNote()
	nm, _ = nm.(Model).detailClick("manual-send:1")
	s, _ = state.Load(path)
	if !strings.Contains(s.String(), "- [ ] Recharge la page → il n'est pas revenu\n  - ✗ le contact est revenu") {
		t.Fatalf("note:\n%s", s.String())
	}
	if len(s.ManualSteps) != 2 {
		t.Error("the note is not a step")
	}
}

func TestCleanSection(t *testing.T) {
	for in, want := range map[string]string{
		"- [ ] a → b":                        "- [ ] a → b",
		"## Tester à la main\n\n- [ ] a → b": "- [ ] a → b",
		"```md\n# Tests\n- [ ] a → b\n```":   "- [ ] a → b",
		"\n Lance x.\n\n- [ ] a → b\n":       "Lance x.\n\n- [ ] a → b",
	} {
		if got := cleanSection(in); got != want {
			t.Errorf("cleanSection(%q) = %q, want %q", in, got, want)
		}
	}

}

func TestParseDraft(t *testing.T) {
	d := parseDraft("verdict: changes\n\nLa PR ajoute le backfill.\n\n**Bloquant** : la migration.\n\n## Commentaires\n" +
		"- `apps/api/src/x.ts:42` : null non géré\n  suite du commentaire\n" +
		"- `./core/y.go:7-9` — renommer\n\n## Autre\nfin\n")
	if d.event() != "REQUEST_CHANGES" {
		t.Fatalf("event %q", d.event())
	}
	if len(d.Comments) != 2 {
		t.Fatalf("comments %+v", d.Comments)
	}
	if c := d.Comments[0]; c.Path != "apps/api/src/x.ts" || c.Line != 42 || c.Body != "null non géré\nsuite du commentaire" {
		t.Fatalf("first %+v", c)
	}
	if c := d.Comments[1]; c.Path != "core/y.go" || c.Line != 7 || c.Body != "renommer" {
		t.Fatalf("second %+v", c)
	}
	want := "La PR ajoute le backfill.\n\n**Bloquant** : la migration.\n\n## Autre\nfin"
	if d.Body != want {
		t.Fatalf("body %q", d.Body)
	}
	if parseDraft("verdict: approve\nok").event() != "APPROVE" || parseDraft("rien").event() != "COMMENT" {
		t.Fatal("verdicts")
	}
}

func TestIsReviewWait(t *testing.T) {
	if !isReviewWait("Valider la review") || isReviewWait("Valider le plan") {
		t.Fatal("isReviewWait")
	}
}

// A review in progress (relecture set) still shows the manual tests.
func TestRelectureKeepsManualSection(t *testing.T) {
	m := Model{}
	c := &chantier.Chantier{Key: "YAK-845", Phase: chantier.Review, State: &state.State{Relecture: "https://github.com/o/r/pull/1"}}
	order := m.sectionOrder(c)
	for _, id := range order {
		if id == "manual" {
			return
		}
	}
	t.Fatalf("no manual section in %v", order)
}
