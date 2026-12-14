package tui

import (
	"strings"
	"testing"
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
