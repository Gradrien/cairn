package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"cairn/internal/chantier"
	"cairn/internal/i18n"
)

// What you can do on a chantier is about one of three things: its ticket,
// its agents, or its code and pull request. Every action is a row of the
// table below, and only there: its key, its label, when it can run, and what
// it runs. The footer, the card, the keys, the menus, the palette and the
// help all read it. A new action is a new row, never a new special case.

type object int

const (
	objTicket object = iota
	objAgent
	objPR
)

var objects = []object{objTicket, objAgent, objPR}

func (o object) title() string {
	return [...]string{"Ticket", i18n.T("Agent", "Agent"), i18n.T("Code & PR", "Code & PR")}[o]
}

// tag marks the object's actions in the palette, so its menu narrows to them.
func (o object) tag() string { return [...]string{"[ticket]", "[agent]", "[pr]"}[o] }

// menuKey opens the object's menu.
func (o object) menuKey() string { return [...]string{"T", "A", "C"}[o] }

type action struct {
	obj object
	key string
	// btn is the action on c: its key, its label there, and whether it can run.
	btn func(m Model, c *chantier.Chantier) button
	run func(m Model) (tea.Model, tea.Cmd)
	// help is what the help says it does.
	help func() string
}

func actions() []action {
	return []action{
		// ── ticket ──
		{objTicket, "v", func(m Model, c *chantier.Chantier) button {
			s := c.State
			return button{"v", i18n.T("Valider", "Approve"), s != nil && s.Waiting != "" && !isPushWait(s.Waiting) && !isPRWait(s.Waiting)}
		}, Model.validate, func() string { return i18n.T("valider ce qui attend", "approve what waits") }},
		{objTicket, "e", func(m Model, c *chantier.Chantier) button {
			return button{"e", i18n.T("Répondre aux questions", "Answer the questions"), c.State != nil && len(c.State.OpenQuestions()) > 0}
		}, func(m Model) (tea.Model, tea.Cmd) { return m.startAnswer(-1) }, func() string { return i18n.T("répondre aux questions", "answer the questions") }},
		{objTicket, "S", func(m Model, c *chantier.Chantier) button {
			return button{"S", i18n.T("Changer le statut", "Set the status"), true}
		}, Model.openStatut, func() string { return i18n.T("changer le statut à la main", "set the status by hand") }},
		{objTicket, "i", func(m Model, c *chantier.Chantier) button {
			plan, _ := m.planOf(c)
			return button{"i", howTitle(), plan != nil && (plan.HowItWorks != "" || c.Phase >= chantier.Build)}
		}, Model.openHow, func() string { return i18n.T("comment ça marche, poser une question", "how it works, ask a question") }},
		{objTicket, "o", func(m Model, c *chantier.Chantier) button {
			return button{"o", i18n.T("Ouvrir dans le tracker", "Open in the tracker"), c.Issue != nil && c.Issue.URL != ""}
		}, Model.openTicket, func() string { return i18n.T("ticket dans son tracker", "ticket in its tracker") }},
		{objTicket, "x", func(m Model, c *chantier.Chantier) button {
			if abandonable(c) {
				return button{"x", i18n.T("Abandonner", "Abandon"), true}
			}
			return button{"x", i18n.T("Fermer", "Close"), c.Phase == chantier.Shipped}
		}, Model.openClose, func() string {
			return i18n.T("fermer un chantier livré, ou l'abandonner", "close a shipped ticket, or abandon one")
		}},

		// ── agents ──
		{objAgent, "enter", func(m Model, c *chantier.Chantier) button {
			return button{"enter", i18n.T("Aller à l'agent", "Go to agent"), len(c.Agents) > 0 || len(c.Workspaces) > 0}
		}, func(m Model) (tea.Model, tea.Cmd) { return m, m.goTo() }, func() string { return i18n.T("aller à l'agent", "go to the agent") }},
		{objAgent, "g", func(m Model, c *chantier.Chantier) button {
			return button{"g", i18n.T("Lancer un agent…", "Start an agent…"), m.cannotLaunch(c, launchFree) == "" || m.cannotLaunch(c, launchPlan) == ""}
		}, Model.openLaunch, func() string {
			return i18n.T("lancer un agent : planifier, ou libre (sans plan)", "start an agent: to plan, or free (no plan)")
		}},
		{objAgent, "p", func(m Model, c *chantier.Chantier) button {
			return button{"p", i18n.T("Planifier", "Plan"), m.cannotLaunch(c, launchPlan) == ""}
		}, Model.plan, func() string {
			return i18n.T("lancer un agent qui écrit le plan", "start an agent that writes the plan")
		}},
		{objAgent, "R", func(m Model, c *chantier.Chantier) button { return m.handoffButton(c) },
			Model.handoff, func() string {
				return i18n.T("repartir à neuf : un agent neuf reprend le chantier", "start afresh: a new agent takes the ticket over")
			}},

		// ── code and PR ──
		{objPR, "d", func(m Model, c *chantier.Chantier) button {
			return button{"d", "Diff", c.Worktree != ""}
		}, func(m Model) (tea.Model, tea.Cmd) { return m, m.diff() }, func() string { return i18n.T("diff de la branche", "branch diff") }},
		{objPR, "h", Model.testButton, Model.testKey, func() string { return i18n.T("tester dans le dépôt principal", "test in the main checkout") }},
		{objPR, "a", func(m Model, c *chantier.Chantier) button {
			return button{"a", i18n.T("Pousser", "Push"), m.canAllowPush(c)}
		}, Model.openPush, func() string { return i18n.T("pousser le commit relu", "push the reviewed commit") }},
		{objPR, "P", func(m Model, c *chantier.Chantier) button {
			s := c.State
			return button{"P", i18n.T("Ouvrir la PR", "Open the PR"), s != nil && c.OpenPR() == nil && !s.PRAllowed() && c.Phase >= chantier.Build && c.Phase != chantier.Shipped}
		}, Model.openPR, func() string { return i18n.T("ouvrir la PR", "open the PR") }},
		{objPR, "f", func(m Model, c *chantier.Chantier) button {
			return button{"f", i18n.T("Corriger la CI", "Fix CI"), m.ciFailed(c)}
		}, Model.fixCI, func() string { return i18n.T("corriger la CI", "fix the CI") }},
		{objPR, "c", func(m Model, c *chantier.Chantier) button {
			return button{"c", i18n.T("Commentaires", "Comments"), len(c.PRs) > 0}
		}, Model.openComments, func() string { return i18n.T("commentaires de la PR", "PR comments") }},
		{objPR, "m", Model.reviewTestsButton, Model.listReviewTests, func() string {
			return i18n.T("relecture : lister les tests à faire à la main", "review: list the tests to do by hand")
		}},
	}
}

// button is a on c, with the table's key.
func (a action) button(m Model, c *chantier.Chantier) button {
	b := a.btn(m, c)
	b.key = a.key
	return b
}

// actionFor is the action run by key, if any.
func actionFor(key string) (action, bool) {
	for _, a := range actions() {
		if a.key == key {
			return a, true
		}
	}
	return action{}, false
}

// act is the button of key for c, with label when set: the card names some
// actions after what it waits for ("Relire le diff"…). Whether it can run is
// always the table's.
func (m Model) act(c *chantier.Chantier, key string, label ...string) button {
	for _, a := range actions() {
		if a.key != key {
			continue
		}
		b := a.button(m, c)
		if len(label) > 0 {
			b.label = label[0]
		}
		return b
	}
	return button{key, key, false}
}

// objectButtons are what can be done on c's object o, in the table's order.
func (m Model) objectButtons(c *chantier.Chantier, o object) []button {
	var out []button
	for _, a := range actions() {
		if a.obj != o {
			continue
		}
		if b := a.button(m, c); b.enabled {
			out = append(out, b)
		}
	}
	return out
}

// openMenu opens the palette on what can be done on the selection's object o.
func (m Model) openMenu(o object) (tea.Model, tea.Cmd) {
	c := m.selected()
	if c == nil {
		return m, nil
	}
	m.overlay, m.palQuery, m.palCursor = "palette", c.Key+" "+o.tag()+" ", 0
	return m, nil
}

// runAction runs the chantier action of key on the selection, or says why
// it cannot run there.
func (m Model) runAction(key string) (tea.Model, tea.Cmd, bool) {
	a, ok := actionFor(key)
	if !ok {
		return m, nil, false
	}
	if m.selected() == nil {
		return m, nil, true
	}
	// Each action checks for itself, and says why it cannot run: the table
	// decides what is offered, the key always reaches the action.
	next, cmd := a.run(m)
	return next.(Model), cmd, true
}
