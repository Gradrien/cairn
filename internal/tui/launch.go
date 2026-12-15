package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"cairn/internal/chantier"
	"cairn/internal/config"
	"cairn/internal/i18n"
	"cairn/internal/journal"
	"cairn/internal/mux"
	"cairn/internal/state"
	"cairn/internal/tracker"
)

// An agent on a ticket always starts the same way, whatever it is asked:
// the ticket gets a worktree and a herdr workspace if it has none (a new
// workspace on its worktree otherwise), a chantier file if it has none, and
// an agent. Only what the agent is asked first differs.
type launchKind int

const (
	launchPlan   launchKind = iota // write the plan with the cairn workflow, then stop
	launchFree                     // nothing: you tell it what to do in its pane
	launchBuild                    // build the approved plan
	launchReview                   // review someone else's PR: a draft review you post
)

func (k launchKind) label() string {
	switch k {
	case launchPlan:
		return i18n.T("Planifier", "Plan")
	case launchFree:
		return i18n.T("Agent libre", "Free agent")
	case launchReview:
		return i18n.T("Relire la PR", "Review the PR")
	}
	return i18n.T("Construire le plan validé", "Build the approved plan")
}

func (k launchKind) about() string {
	switch k {
	case launchPlan:
		return i18n.T("écrit le plan, puis attend ta validation", "writes the plan, then waits for your approval")
	case launchFree:
		return i18n.T("sans plan : tu lui dis quoi faire dans son pane", "no plan: you tell it what to do in its pane")
	case launchReview:
		return i18n.T("lit la PR et écrit un brouillon de relecture, que tu postes", "reads the PR and writes a draft review, which you post")
	}
	return i18n.T("reprend le plan validé", "takes up the approved plan")
}

// launchTag is what the palette's launch entries share, to narrow it to them.
func launchTag() string { return i18n.T("[lancer]", "[start]") }

// openLaunch opens the palette on the ways to start an agent on the selection.
func (m Model) openLaunch() (tea.Model, tea.Cmd) {
	if m.selected() == nil {
		return m, nil
	}
	m.overlay, m.palQuery, m.palCursor = "palette", m.selected().Key+" "+launchTag()+" ", 0
	return m, nil
}

// launchEntries are the agents the selected chantier can start.
func (m Model) launchEntries() []palEntry {
	c := m.selected()
	if c == nil {
		return nil
	}
	var out []palEntry
	for _, k := range launchKinds {
		k := k
		if m.cannotLaunch(c, k) != "" {
			continue
		}
		out = append(out, palEntry{sDim.Render("›"), c.Key + " · " + launchTag() + " " + k.label() + " · " + k.about(), "g",
			func(m Model) (tea.Model, tea.Cmd) {
				m.overlay = ""
				return m.launch(m.selected(), k, "")
			}})
	}
	return out
}

// launchKinds are what g offers, in its order.
var launchKinds = []launchKind{launchReview, launchPlan, launchFree}

// canLaunchAny: g has something to offer on c.
func (m Model) canLaunchAny(c *chantier.Chantier) bool {
	for _, k := range launchKinds {
		if m.cannotLaunch(c, k) == "" {
			return true
		}
	}
	return false
}

// cannotLaunch says why an agent of kind cannot start on c, "" if it can.
func (m Model) cannotLaunch(c *chantier.Chantier, k launchKind) string {
	p := m.projectOf(c)
	switch {
	case c == nil:
		return "-"
	case p == nil:
		return i18n.T("ce ticket n'appartient à aucun projet suivi", "this ticket belongs to no followed project")
	case k == launchReview:
		switch {
		case !c.ForReview || c.OpenPR() == nil:
			return i18n.T("pas de PR d'un autre à relire", "no PR of someone else to review")
		case c.Worktree != "" && !c.Main:
			return i18n.T("la relecture a déjà son worktree : entrée pour y aller", "the review already has its worktree: enter to go there")
		case c.State != nil && c.State.Relecture == "":
			return i18n.T("c'est déjà un chantier à toi", "it is already a ticket of yours")
		}
	case k == launchPlan && c.Issue == nil:
		return i18n.T("ticket introuvable dans le tracker du projet", "ticket not found in the project's tracker")
	case c.Worktree == "" && c.Issue == nil:
		return i18n.T("ni worktree ni ticket : rien sur quoi le lancer", "neither worktree nor ticket: nothing to start it on")
	}
	return ""
}

// launch starts an agent of kind on c. text, when set, opens the message
// said once it started.
func (m Model) launch(c *chantier.Chantier, k launchKind, text string) (tea.Model, tea.Cmd) {
	if c == nil {
		return m, nil
	}
	if why := m.cannotLaunch(c, k); why != "" {
		m.say("", fmt.Errorf("%s : %s", c.Key, why))
		return m, nil
	}
	p := m.projectOf(c)
	if k == launchReview {
		// Its own worktree on the PR's last commit (forks included) and
		// its own chantier file: the same path as w.
		pr := c.OpenPR()
		return m.startReview(p, tracker.ReviewPR{Number: pr.Number, Title: c.Title(), URL: pr.URL, Branch: pr.Branch})
	}
	if k == launchPlan && p.tr == nil {
		m.say("", fmt.Errorf("%s : %s", c.Key, i18n.T("ticket introuvable dans le tracker du projet", "ticket not found in the project's tracker")))
		return m, nil
	}
	cfg, tr, agents := p.cfg, p.tr, m.snap.Agents
	key, title := strings.ToUpper(c.Key), c.Title()
	issue := c.Issue
	lower := strings.ToLower(key)
	statePath := state.PathFor(config.ChantiersDir(), key)
	// A ticket with no worktree of its own gets one (the main checkout is
	// shared: never work in it).
	// The build carries on where the plan was written.
	wt, newWT := c.Worktree, c.Worktree == "" || (c.Main && k != launchBuild)
	var branch string
	if newWT {
		_, num, _ := strings.Cut(lower, "-")
		branch = cfg.BranchPrefix + lower + "-" + chantier.Slug(title, 50)
		wt = filepath.Join(cfg.WorktreeParent, filepath.Base(cfg.Repo)+"-"+num)
	}
	kind := cfg.AgentKind
	if kind == "" {
		kind = "claude"
	}
	model := cfg.ModelBuild
	if k == launchPlan {
		model = cfg.ModelPlan
	}
	if kind != "claude" {
		model = ""
	}
	guide := ""
	if tr != nil {
		guide = tr.Guide(key)
	}
	if text == "" {
		m.busy = fmt.Sprintf(i18n.T("Lancement de %s…", "Starting %s…"), key)
	} else {
		m.busy = i18n.T("Nouvel agent…", "New agent…")
	}
	return m, func() tea.Msg {
		var pane string
		var err error
		if newWT {
			if _, err := os.Stat(wt); err == nil {
				return doneMsg{err: fmt.Errorf(i18n.T("%s existe déjà", "%s already exists"), wt)}
			}
			_ = exec.Command("git", "-C", cfg.Repo, "fetch", "--quiet", "origin").Run()
			_, pane, err = mux.CreateWorktree(cfg.Repo, branch, cfg.Base, wt, key)
		} else {
			_, pane, err = mux.CreateWorkspaceNoFocus(key, wt)
		}
		if err != nil {
			return doneMsg{err: err}
		}
		// The chantier file: what the agent keeps up to date, and what
		// keeps the push, the PR and the merge yours (cairn guard).
		switch s, _ := state.Load(statePath); {
		case s == nil && k == launchFree:
			err = state.NewFree(statePath, key, title).Save()
		case s == nil:
			err = state.New(statePath, key, title).Save()
		case s.Phase == "todo" || s.Phase == "":
			// A local ticket waiting to start.
			s.Set("phase", map[launchKind]string{launchPlan: "plan", launchFree: "build", launchBuild: "build"}[k])
			err = s.Save()
		}
		if err != nil {
			return doneMsg{err: err}
		}
		name := mux.FreeName(lower, agents)
		if err := mux.StartAgent(name, kind, pane, modelArgs(kind, model)...); err != nil {
			return doneMsg{err: fmt.Errorf(i18n.T("worktree prêt, mais l'agent n'a pas démarré : %w", "worktree ready, but the agent did not start: %w"), err), refresh: true}
		}
		var done, event string
		switch k {
		case launchPlan:
			err = mux.Prompt(name, chantier.PlanPrompt(key, title, statePath, guide))
			done = fmt.Sprintf(i18n.T("%s : l'agent %s écrit le plan.", "%s: agent %s is writing the plan."), key, name)
			event = "plan lancé (" + name + ")"
		case launchFree:
			done = fmt.Sprintf(i18n.T("%s : l'agent libre %s attend tes consignes dans son pane (entrée pour y aller).", "%s: free agent %s waits for your instructions in its pane (enter to go there)."), key, name)
			event = "agent libre lancé (" + name + ")"
		case launchBuild:
			err = mux.Prompt(name, chantier.FreshBuildPrompt(key, statePath))
			done = fmt.Sprintf(i18n.T(" L'agent %s lance le build.", " Agent %s starts the build."), name)
			event = "nouvel agent pour le build"
		}
		if model != "" {
			event += " · modèle : " + model
		}
		_ = journal.Append(config.ChantiersDir(), key, event)
		if issue != nil && tr != nil && k != launchBuild {
			if moved, err := tr.Start(*issue); moved && err == nil {
				done += i18n.T(" Ticket passé en cours.", " Ticket moved to in progress.")
			}
		}
		return doneMsg{text: text + done, err: err, refresh: true}
	}
}
