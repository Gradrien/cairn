package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"cairn/internal/state"
)

func TestManualTestSection(t *testing.T) {
	t.Setenv("CAIRN_HOME", t.TempDir())
	m := selectKey(t, fixture(t, 120, 40), "YAK-800")
	c := m.selected()
	path := filepath.Join(t.TempDir(), "YAK-800.md")
	plan := "---\nphase: build\nattente: Prêt à pousser — export\n---\n# YAK-800 · Export\n\n- [x] fait\n\n" +
		"## Tester à la main\nLance `pnpm dev`, ouvre /freelances.\n\n" +
		"- [ ] Clique sur « Exporter » → un fichier `freelances.csv` se télécharge\n" +
		"- [ ] Ouvre le fichier → la colonne Modèle est remplie\n\n## Preuves\n- ok\n"
	if err := os.WriteFile(path, []byte(plan), 0o644); err != nil {
		t.Fatal(err)
	}
	c.State, _ = state.Load(path)

	d := m.detailLayout(m.detailWidth())
	text := ansi.Strip(strings.Join(d.lines, "\n"))
	for _, want := range []string{"Tester à la main 0/2", "· Lance pnpm dev", "1. Clique sur « Exporter » → un fichier freelances.csv", "2. Ouvre le fichier"} {
		if !strings.Contains(text, want) {
			t.Errorf("detail misses %q:\n%s", want, text)
		}
	}
	if sub := m.cardFor(c).sub; !strings.Contains(sub, "test à la main 0/2") {
		t.Errorf("card sub: %q", sub)
	}

	// A click on a step opens its actions; « ça marche » ticks it.
	if !hasTarget(d.targets, "manual:0") {
		t.Fatal("step 1 is not clickable")
	}
	nm, _ := m.detailClick("manual:0")
	m = nm.(Model)
	text = ansi.Strip(strings.Join(m.detailLayout(m.detailWidth()).lines, "\n"))
	for _, want := range []string{"› ✓ ça marche", "› ✗ ça ne marche pas", "› ✎ laisser une note"} {
		if !strings.Contains(text, want) {
			t.Fatalf("actions miss %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "› ↑ envoyer cette étape") {
		t.Error("nothing to send on a step without verdict nor note")
	}
	nm, _ = m.detailClick("manual-ok:0")
	m = nm.(Model)
	s, _ := state.Load(path)
	if !s.ManualSteps[0].Done || s.ManualSteps[1].Done {
		t.Fatalf("ticked: %+v", s.ManualSteps)
	}
	if text := ansi.Strip(strings.Join(m.detailLayout(m.detailWidth()).lines, "\n")); !strings.Contains(text, "Tester à la main 1/2") || !strings.Contains(text, "✓  1. Clique") || strings.Contains(text, "› ✓ ça marche") {
		t.Errorf("after tick:\n%s", text)
	}
	// A ticked step is unticked only on purpose.
	nm, _ = m.detailClick("manual:0")
	nm, _ = nm.(Model).detailClick("manual-reset:0")
	m = nm.(Model)
	if s, _ := state.Load(path); s.ManualSteps[0].Done {
		t.Fatal("« pas encore testé » unticks it")
	}

	// « ça ne marche pas » marks it here and opens a note box: nothing goes
	// to the agent yet.
	nm, _ = m.detailClick("manual:1")
	nm, cmd := nm.(Model).detailClick("manual-ko:1")
	m = nm.(Model)
	if !m.manualAsk || cmd != nil {
		t.Fatal("the box opens, nothing is sent")
	}
	m = press(t, m, "v", "i", "d", "e")
	if m.manualText != "vide" || !strings.Contains(ansi.Strip(strings.Join(m.detailLayout(m.detailWidth()).lines, "\n")), "ce que tu vois à la place") {
		t.Fatalf("typed %q", m.manualText)
	}
	m = press(t, m, "enter")
	id1 := manualKey("YAK-800", s.ManualSteps[1].Text)
	if m.manualAsk || m.manual.get(id1) != (manualDraft{KO: true, Note: "vide"}) {
		t.Fatalf("enter keeps the note: %+v", m.manual.get(id1))
	}
	if _, sent := m.answered[id1]; sent {
		t.Fatal("a note is not sent")
	}
	// A note on a step that works, too.
	nm, _ = m.detailClick("manual:0")
	nm, _ = nm.(Model).detailClick("manual-note:0")
	m = press(t, nm.(Model), "l", "e", "n", "t", "enter")
	text = ansi.Strip(strings.Join(m.detailLayout(m.detailWidth()).lines, "\n"))
	for _, want := range []string{"Tester à la main 0/2 · 1 ✗", "✗  2. Ouvre le fichier", "✎ vide  · pas encore envoyée", "✎ lent", "› ↑ tout envoyer à l'agent (2)"} {
		if !strings.Contains(text, want) {
			t.Errorf("drafts miss %q:\n%s", want, text)
		}
	}
	if !strings.Contains(m.cardFor(c).sub, "2 retour(s) à envoyer") {
		t.Errorf("card sub: %q", m.cardFor(c).sub)
	}
	// They survive a restart.
	if again := loadManual(manualPath()); again.get(id1).Note != "vide" {
		t.Error("drafts are not on disk")
	}

	// One message for all of them.
	p := manualPrompt("YAK-800", path, "Lance pnpm dev.", []manualReport{
		{n: 1, step: "Clique sur « Exporter »", note: "lent"},
		{n: 2, step: "Ouvre le fichier → la colonne Modèle est remplie", ko: true, note: "vide"},
	})
	for _, want := range []string{"Étape 1 : « Clique", "Note de l'humain : « lent »", "Étape 2, ne marche pas", "« vide »", "Ne coche pas ces étapes", "Lance pnpm dev.", "Les notes sont des remarques"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt misses %q:\n%s", want, p)
		}
	}
	if len(m.manualPending(c)) != 2 {
		t.Fatal("two steps to send")
	}

	// « tout envoyer » sends both in one go, and they leave the drafts.
	nm, cmd = m.detailClick("manual-sendall")
	m = nm.(Model)
	if cmd == nil || len(m.manualPending(c)) != 0 || m.answered[id1] != "vide" {
		t.Fatalf("send all: pending %v, answered %q", m.manualPending(c), m.answered[id1])
	}
	// Once sent, a step shows it, until it is ticked.
	text = ansi.Strip(strings.Join(m.detailLayout(m.detailWidth()).lines, "\n"))
	if !strings.Contains(text, "↑  2. Ouvre le fichier") || !strings.Contains(text, "↳ envoyé à l'agent : vide") {
		t.Errorf("sent:\n%s", text)
	}
	nm, _ = m.detailClick("manual:1")
	nm, _ = nm.(Model).detailClick("manual-ok:1")
	if _, still := nm.(Model).answered[id1]; still {
		t.Error("ticking drops the report")
	}
}

func hasTarget(ts []string, want string) bool {
	for _, t := range ts {
		if t == want {
			return true
		}
	}
	return false
}
