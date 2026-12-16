package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"cairn/internal/chantier"
	"cairn/internal/config"
	"cairn/internal/i18n"
	"cairn/internal/journal"
	"cairn/internal/mux"
	"cairn/internal/state"
)

// The manual test, in the detail. Each step gets a verdict and, if you
// like, a note; neither goes to the agent on its own. A click on a step
// opens its actions: « ça marche » ticks it in the plan, « ça ne marche pas »
// marks it failing here and opens a note box, « note » keeps a remark,
// « envoyer » sends that one step to the agent. Under the steps, « tout
// envoyer » sends every failing step and every note in one message, once
// you have been through them all. Verdicts and notes not sent yet are
// drafts: they stay in ~/.cairn/cache/manual.json across restarts.

// manualKey identifies a step across reloads of the plan; reports sent live
// in m.answered under it, drafts in the manual store.
func manualKey(key, step string) string { return answerKey(key, "manual\x00"+step) }

// manualDraft is what the human found on a step and has not sent yet.
type manualDraft struct {
	KO   bool   `json:"ko,omitempty"`   // it does not work
	Note string `json:"note,omitempty"` // what they saw, or a remark
}

func (d manualDraft) pending() bool { return d.KO || d.Note != "" }

type manualStore struct {
	path   string
	drafts map[string]manualDraft
}

func manualPath() string { return filepath.Join(config.Dir(), "cache", "manual.json") }

func loadManual(path string) *manualStore {
	s := &manualStore{path: path, drafts: map[string]manualDraft{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s.drafts)
	}
	if s.drafts == nil {
		s.drafts = map[string]manualDraft{}
	}
	return s
}

func (s *manualStore) get(id string) manualDraft {
	if s == nil {
		return manualDraft{}
	}
	return s.drafts[id]
}

func (s *manualStore) set(id string, d manualDraft) {
	d.Note = strings.TrimSpace(d.Note)
	if d.pending() {
		s.drafts[id] = d
	} else {
		delete(s.drafts, id)
	}
	if s.path == "" {
		return
	}
	if b, err := json.MarshalIndent(s.drafts, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
		_ = os.WriteFile(s.path, b, 0o644)
	}
}

// drafts is the manual store, read on first use.
func (m *Model) drafts() *manualStore {
	if m.manual == nil {
		m.manual = loadManual(manualPath())
	}
	return m.manual
}

func (m *Model) closeManual() { m.manualSel, m.manualAsk, m.manualText = "", false, "" }

// manualPending lists the steps of c with a verdict or a note to send.
func (m Model) manualPending(c *chantier.Chantier) []int {
	if c == nil || c.State == nil || m.manual == nil {
		return nil
	}
	var out []int
	for i, t := range c.State.ManualSteps {
		d := m.manual.get(manualKey(c.Key, t.Text))
		if d.Note != "" || (d.KO && !t.Done) {
			out = append(out, i)
		}
	}
	return out
}

func (m Model) manualClick(kind string, i int) (tea.Model, tea.Cmd) {
	c := m.selected()
	if kind == "manual-sendall" {
		m.closeManual()
		return m.sendManual(m.manualPending(c))
	}
	if c == nil || c.State == nil || i < 0 || i >= len(c.State.ManualSteps) {
		return m, nil
	}
	step := c.State.ManualSteps[i]
	id := manualKey(c.Key, step.Text)
	st := m.drafts()
	d := st.get(id)
	switch kind {
	case "manual-ok":
		m.closeManual()
		d.KO = false
		st.set(id, d)
		if !step.Done {
			return m.tickManual(i, true)
		}
	case "manual-ko":
		d.KO = true
		st.set(id, d)
		m.manualSel, m.manualAsk, m.manualText, m.detailFocus = id, true, d.Note, true
		if step.Done {
			return m.tickManual(i, false)
		}
	case "manual-reset":
		m.closeManual()
		d.KO = false
		st.set(id, d)
		if step.Done {
			return m.tickManual(i, false)
		}
	case "manual-note":
		m.manualSel, m.manualAsk, m.manualText, m.detailFocus = id, true, d.Note, true
	case "manual-send":
		m.closeManual()
		return m.sendManual([]int{i})
	default: // a click on the step itself opens or closes its actions
		if m.manualSel == id {
			m.closeManual()
		} else {
			m.manualSel, m.manualAsk, m.manualText = id, false, ""
		}
	}
	return m, nil
}

// tickManual checks or unchecks a step in the plan file itself: the agent
// sees what the human already tried. A ticked step drops its report.
func (m Model) tickManual(i int, done bool) (tea.Model, tea.Cmd) {
	c := m.selected()
	s, err := state.Load(c.State.Path)
	if err != nil {
		m.say("", err)
		return m, nil
	}
	if s == nil || i >= len(s.ManualSteps) || !s.TickManual(i, done) {
		return m, nil
	}
	if err := s.Save(); err != nil {
		m.say("", err)
		return m, nil
	}
	if done {
		delete(m.answered, manualKey(c.Key, s.ManualSteps[i].Text))
	}
	c.State = s // the watcher reloads it too
	return m, nil
}

func (m Model) manualKeyPress(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyCtrlC:
		return m, tea.Quit
	case tea.KeyEsc:
		m.manualAsk, m.manualText = false, ""
	case tea.KeyEnter:
		return m.keepManualNote()
	case tea.KeyBackspace:
		if r := []rune(m.manualText); len(r) > 0 {
			m.manualText = string(r[:len(r)-1])
		}
	case tea.KeySpace:
		m.manualText += " "
	case tea.KeyRunes:
		m.manualText += string(k.Runes)
	}
	return m, nil
}

// keepManualNote saves the box as the step's note, without sending it; an
// empty box drops the note.
func (m Model) keepManualNote() (tea.Model, tea.Cmd) {
	st := m.drafts()
	d := st.get(m.manualSel)
	d.Note = m.manualText
	st.set(m.manualSel, d)
	m.closeManual()
	return m, nil
}

// manualBox is the note input drawn under a step.
func (m Model) manualBox(w int, ko bool) []string {
	inner := max(10, w-10)
	text := m.manualText + sKey.Render("▏")
	if m.manualText == "" {
		hint := i18n.T("ex. : marche, mais le bouton met 3 s à répondre", "e.g. works, but the button takes 3 s to respond")
		if ko {
			hint = i18n.T("ex. : rien ne se télécharge, la colonne Modèle est vide", "e.g. nothing downloads, the Model column is empty")
		}
		text = sKey.Render("▏") + sDim.Render(hint)
	}
	head := i18n.T("✎ note, gardée ici jusqu'à l'envoi", "✎ note, kept here until you send it")
	if ko {
		head = i18n.T("✎ ce que tu vois à la place, gardé ici jusqu'à l'envoi", "✎ what you see instead, kept here until you send it")
	}
	border := warn
	if ko {
		border = danger
	}
	content := []string{sMuted.Render(head)}
	content = append(content, wrap(text, inner, "")...)
	content = append(content, sKey.Render("↵")+sMuted.Render(i18n.T(" garder la note   ", " keep the note   "))+sKey.Render("esc")+sMuted.Render(i18n.T(" fermer", " close")))
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).Padding(0, 1).Width(inner + 2).
		Render(strings.Join(content, "\n"))
	out := strings.Split(box, "\n")
	for i := range out {
		out[i] = "       " + out[i]
	}
	return out
}

// manualReport is one step in a report to the agent.
type manualReport struct {
	n    int // 1-based
	step string
	ko   bool
	note string
}

func manualPrompt(key, path, setup string, rs []manualReport) string {
	var b strings.Builder
	ko := 0
	for _, r := range rs {
		if r.ko {
			ko++
		}
	}
	fmt.Fprintf(&b, i18n.T("Test à la main de %s : retours de l'humain.\n", "Manual test of %s: the human's report.\n"), key)
	if setup != "" {
		fmt.Fprintf(&b, i18n.T("Préparation suivie : %s\n", "Setup followed: %s\n"), setup)
	}
	for _, r := range rs {
		b.WriteString("\n")
		switch {
		case r.ko && r.note != "":
			fmt.Fprintf(&b, i18n.T("- Étape %d, ne marche pas : « %s »\n  Ce que l'humain voit à la place : « %s »\n", "- Step %d, does not work: \"%s\"\n  What the human sees instead: \"%s\"\n"), r.n, r.step, r.note)
		case r.ko:
			fmt.Fprintf(&b, i18n.T("- Étape %d, ne marche pas : « %s »\n", "- Step %d, does not work: \"%s\"\n"), r.n, r.step)
		default:
			fmt.Fprintf(&b, i18n.T("- Étape %d : « %s »\n  Note de l'humain : « %s »\n", "- Step %d: \"%s\"\n  The human's note: \"%s\"\n"), r.n, r.step, r.note)
		}
	}
	b.WriteString("\n")
	if ko > 0 {
		fmt.Fprintf(&b, i18n.T("Retire d'abord l'attente du plan si elle dit que c'est prêt. Pour chaque étape qui ne marche pas, trouve la cause et corrige-la, "+
			"avec un test qui la couvre si c'est possible. Si c'est l'étape qui est fausse (mauvais bouton, mauvaise attente), corrige-la dans "+
			"« ## Tester à la main » de %s et dis-le. Ne coche pas ces étapes : l'humain les refera. ",
			"First remove the plan's waiting line if it says it is ready. For each step that does not work, find the cause and fix it, "+
				"with a test covering it if you can. If the step itself is wrong (wrong button, wrong expectation), fix it in "+
				"\"## Tester à la main\" of %s and say so. Do not tick those steps: the human will try them again. "), path)
	}
	if ko < len(rs) {
		b.WriteString(i18n.T("Les notes sont des remarques de l'humain : traite celles qui demandent un changement, et dis ce que tu fais des autres. ",
			"Notes are the human's remarks: act on those that ask for a change, and say what you make of the others. "))
	}
	b.WriteString(i18n.T("Garde le plan vrai, lance `cairn sync`, puis remets l'attente qui convient (`attente: Prêt à pousser — …` si c'est prêt) et arrête-toi.",
		"Keep the plan true, run `cairn sync`, then set the right waiting line (`attente: Prêt à pousser — …` if it is ready) and stop."))
	return b.String()
}

// sendManual sends the verdicts and notes of steps idx in one message to
// the agent (for a review, notes them under the steps in the plan), then
// drops them from the drafts.
func (m Model) sendManual(idx []int) (tea.Model, tea.Cmd) {
	c := m.selected()
	if c == nil || c.State == nil {
		return m, nil
	}
	st := m.drafts()
	var rs []manualReport
	var ids []string
	for _, i := range idx {
		if i < 0 || i >= len(c.State.ManualSteps) {
			continue
		}
		t := c.State.ManualSteps[i]
		id := manualKey(c.Key, t.Text)
		d := st.get(id)
		if !d.pending() {
			continue
		}
		rs = append(rs, manualReport{n: i + 1, step: plainMD(t.Text), ko: d.KO && !t.Done, note: d.Note})
		ids = append(ids, id)
	}
	if len(rs) == 0 {
		m.say(i18n.T("Rien à envoyer : marque une étape qui ne marche pas, ou laisse une note.", "Nothing to send: mark a step that does not work, or leave a note."), nil)
		return m, nil
	}
	if c.ForReview {
		return m.noteReviewSteps(c, rs, ids)
	}
	pane := agentPane(c)
	if pane == "" {
		m.say(fmt.Sprintf(i18n.T("Aucun agent sur %s pour recevoir le retour : tes notes restent ici.", "No agent on %s to receive the report: your notes stay here."), c.Key), nil)
		return m, nil
	}
	var setup []string
	for _, l := range c.State.ManualSetup {
		setup = append(setup, plainMD(l))
	}
	prompt := manualPrompt(c.Key, planPath(c), strings.Join(setup, " "), rs)
	var nums []string
	for k, r := range rs {
		shown := r.note
		if shown == "" {
			shown = i18n.T("ne marche pas", "does not work")
		}
		m.answered[ids[k]] = shown
		st.set(ids[k], manualDraft{})
		nums = append(nums, fmt.Sprint(r.n))
	}
	key, list := c.Key, strings.Join(nums, ", ")
	text := fmt.Sprintf(i18n.T("Étape %s envoyée à l'agent de %s.", "Step %s sent to %s's agent."), list, key)
	if len(rs) > 1 {
		text = fmt.Sprintf(i18n.T("Étapes %s envoyées à l'agent de %s, en un message.", "Steps %s sent to %s's agent, in one message."), list, key)
	}
	return m, func() tea.Msg {
		_ = journal.Append(config.ChantiersDir(), key, fmt.Sprintf("test à la main : retours sur l'étape %s", list))
		return doneMsg{text: text, err: mux.Prompt(pane, prompt)}
	}
}

// tickSide checks or unchecks a side effect in the plan file: the human
// verified the behaviour. The agent sees it there, and the merge checklist
// counts it.
func (m Model) tickSide(i int) (tea.Model, tea.Cmd) {
	c := m.selected()
	if c == nil || c.State == nil {
		return m, nil
	}
	s, err := state.Load(c.State.Path)
	if err != nil {
		m.say("", err)
		return m, nil
	}
	if s == nil || i < 0 || i >= len(s.SideEffects) {
		return m, nil
	}
	done := !s.SideEffects[i].Done
	if !s.TickSide(i, done) {
		return m, nil
	}
	if err := s.Save(); err != nil {
		m.say("", err)
		return m, nil
	}
	c.State = s // the watcher reloads it too
	if done {
		_ = journal.Append(config.ChantiersDir(), c.Key, "effet de bord vérifié")
		m.say(i18n.T("Effet de bord coché dans le plan.", "Side effect ticked in the plan."), nil)
	} else {
		m.say(i18n.T("Effet de bord décoché.", "Side effect unticked."), nil)
	}
	return m, nil
}
