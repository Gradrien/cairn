package tui

import (
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"cairn/internal/chantier"
	"cairn/internal/config"
	"cairn/internal/i18n"
	"cairn/internal/journal"
	"cairn/internal/state"
)

// The statut of a chantier is the phase a human sets by hand when the one
// cairn derives is wrong (a pull request closed, a bot's PR…). It is the
// statut: field of the chantier file and wins until set back to automatic.

// statutWord is what the palette's statut entries share, to narrow it to them.
func statutWord() string { return i18n.T("statut", "status") }

// openStatut opens the palette on the statut entries of the selected chantier.
func (m Model) openStatut() (tea.Model, tea.Cmd) {
	if m.selected() == nil {
		return m, nil
	}
	m.overlay, m.palQuery, m.palCursor = "palette", m.selected().Key+" "+statutWord()+" →", 0
	return m, nil
}

// statutEntries are the phases the selected chantier can be set to.
func (m Model) statutEntries() []palEntry {
	c := m.selected()
	if c == nil {
		return nil
	}
	var out []palEntry
	for _, p := range []chantier.Phase{chantier.ToPlan, chantier.Plan, chantier.Build, chantier.Review, chantier.Shipped} {
		p := p
		icon, label := sDim.Render("›"), p.Label()
		if p == chantier.Build {
			label += i18n.T(" (en cours)", " (in progress)")
		}
		if p == c.Phase {
			icon = sGood.Render("✓")
		}
		out = append(out, palEntry{icon, c.Key + " · " + statutWord() + " → " + label, "S", func(m Model) (tea.Model, tea.Cmd) {
			m.overlay = ""
			return m.setStatut(p.Statut())
		}})
	}
	if c.Manual {
		out = append(out, palEntry{sDim.Render("↺"), c.Key + " · " + statutWord() + i18n.T(" automatique (selon PR et plan)", " automatic (from PRs and plan)"), "S", func(m Model) (tea.Model, tea.Cmd) {
			m.overlay = ""
			return m.setStatut("")
		}})
	}
	return out
}

// setStatut writes the statut of the selected chantier; "" goes back to
// the phase cairn derives.
func (m Model) setStatut(value string) (tea.Model, tea.Cmd) {
	c := m.selected()
	if c == nil {
		return m, nil
	}
	s := c.State
	if s == nil {
		if value == "" {
			return m, nil
		}
		path := state.PathFor(config.ChantiersDir(), c.Key)
		if err := os.MkdirAll(config.ChantiersDir(), 0o755); err != nil {
			m.say("", err)
			return m, nil
		}
		// No phase: once back to automatic, the PRs and the worktree decide.
		s = state.Parse(path, "---\nticket: "+c.Key+"\n---\n# "+c.Key+" · "+c.Title()+"\n")
	}
	s.Set("statut", value)
	if err := s.Save(); err != nil {
		m.say("", err)
		return m, nil
	}
	text := c.Key + i18n.T(" : statut automatique.", ": automatic status.")
	entry := "statut automatique"
	if p, ok := chantier.ParsePhase(value); ok {
		text = c.Key + i18n.T(" passé à la main en ", " set by hand to ") + strings.ToLower(p.Label()) + "."
		entry = "statut forcé : " + p.String()
	}
	_ = journal.Append(config.ChantiersDir(), c.Key, entry)
	return m, func() tea.Msg { return doneMsg{text: text, refresh: true} }
}
