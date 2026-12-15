package tui

import (
	"strings"
	"testing"

	"cairn/internal/chantier"
	"cairn/internal/tracker"
)

// Every action is one row: one key, never taken by a global key.
func TestActionKeysAreUnique(t *testing.T) {
	global := map[string]bool{"q": true, "esc": true, "tab": true, "/": true, "?": true, "ctrl+k": true, "t": true,
		"n": true, "w": true, "s": true, "l": true, "r": true, "U": true, "T": true, "A": true, "C": true, "j": true, "k": true, "z": true}
	seen := map[string]bool{}
	for _, a := range actions() {
		if seen[a.key] || global[a.key] {
			t.Errorf("key %q taken twice", a.key)
		}
		seen[a.key] = true
	}
}

// A ticket already at work can still get another agent, with or without a plan.
func TestLaunchOnAnyTicket(t *testing.T) {
	m := fixture(t, 160, 45)
	for i, c := range m.chantiers {
		if c.Key == "YAK-712" { // in build, with its worktree and agent
			m.cursor = i
		}
	}
	m = press(t, m, "g")
	if m.overlay != "palette" {
		t.Fatalf("g opens the launch choices, got %q", m.overlay)
	}
	var labels []string
	for _, e := range m.paletteFound() {
		labels = append(labels, e.label)
	}
	all := strings.Join(labels, "\n")
	if !strings.Contains(all, "Agent libre") || !strings.Contains(all, "Planifier") || len(labels) != 2 {
		t.Errorf("launch choices:\n%s", all)
	}
}

// T, A and C narrow the palette to the selection's ticket, agents or code.
func TestObjectMenus(t *testing.T) {
	m := fixture(t, 160, 45)
	for i, c := range m.chantiers {
		if c.Key == "YAK-800" {
			m.cursor = i
		}
	}
	for _, o := range objects {
		mm := press(t, m, o.menuKey())
		found := mm.paletteFound()
		if mm.overlay != "palette" || len(found) != len(m.objectButtons(m.selected(), o)) {
			t.Errorf("%s menu: %d entries, want %d", o.title(), len(found), len(m.objectButtons(m.selected(), o)))
		}
		for _, e := range found {
			if !strings.Contains(e.label, "YAK-800 · "+o.tag()) {
				t.Errorf("%s menu shows %q", o.title(), e.label)
			}
		}
	}
	mm := press(t, m, "C")
	if !hasButton(mm.objectButtons(mm.selected(), objPR), "a", "Pousser") {
		t.Error("Pousser is in the Code & PR menu")
	}
}

// Someone else's PR in the list: g starts its review, as w does.
func TestLaunchReview(t *testing.T) {
	m := fixture(t, 160, 45)
	c := &chantier.Chantier{Key: "YAK-773", Phase: chantier.Review, Branch: "paul/yak-773", ForReview: true,
		Issue: &tracker.Issue{ID: "YAK-773", Title: "Supprimer un contact client"},
		PRs:   []tracker.PullRequest{{Number: 3377, State: "open", URL: "https://github.com/o/r/pull/3377", Branch: "paul/yak-773"}}}
	m.chantiers = append(m.chantiers, c)
	m.all = m.chantiers
	m.rebuildOrder()
	m = selectKey(t, m, "YAK-773")
	m = press(t, m, "g")
	found := m.paletteFound()
	if len(found) == 0 || !strings.Contains(found[0].label, "Relire la PR") {
		t.Fatalf("g offers the review first: %v", found)
	}
	next, cmd := found[0].run(m)
	if mm := next.(Model); cmd == nil || !strings.Contains(mm.busy, "relecture de #3377") {
		t.Fatalf("the review starts: busy %q", mm.busy)
	}

	// Its own ticket is never reviewed in its place.
	c.ForReview = false
	if m.cannotLaunch(c, launchReview) == "" {
		t.Error("only someone else's PR is reviewed")
	}
}
