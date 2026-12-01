package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"cairn/internal/chantier"
	"cairn/internal/ci"
	"cairn/internal/config"
	"cairn/internal/i18n"
	"cairn/internal/journal"
	"cairn/internal/mux"
	"cairn/internal/state"
)

// agentOf is the agent to talk to for a chantier, one waiting first; the
// zero Agent if none.
func agentOf(c *chantier.Chantier) mux.Agent {
	for _, want := range []string{"idle", "done", "blocked", ""} {
		for _, a := range c.Agents {
			if want == "" || a.Status == want {
				return a
			}
		}
	}
	return mux.Agent{}
}

// agentPane is the pane of the agent to talk to for a chantier, "" if none.
func agentPane(c *chantier.Chantier) string { return agentOf(c).PaneID }

func planPath(c *chantier.Chantier) string {
	if c.State != nil {
		return c.State.Path
	}
	return state.PathFor(config.ChantiersDir(), c.Key)
}

// fixCI hands the failing checks' logs to the chantier's agent.
func (m Model) fixCI() (tea.Model, tea.Cmd) {
	c := m.selected()
	url, num := m.prURLOf()
	if c == nil || url == "" {
		return m, nil
	}
	pane := agentPane(c)
	key, plan := c.Key, planPath(c)
	m.busy = i18n.T("Récupération des logs de CI…", "Fetching CI logs…")
	return m, func() tea.Msg {
		path, names, err := ci.FailedLogs(url, filepath.Join(config.Dir(), "cache", "ci"), key)
		if err != nil {
			return doneMsg{err: err}
		}
		if pane == "" {
			return doneMsg{text: fmt.Sprintf(i18n.T("Logs de CI dans %s (aucun agent sur ce chantier pour les traiter).", "CI logs in %s (no agent on this ticket to handle them)."), tilde(path))}
		}
		prompt := fmt.Sprintf(i18n.T("La CI de la PR #%d échoue (%s). Les logs des étapes en échec sont dans %s. "+
			"Fais-les lire par le sous-agent cairn-runner (il rend les échecs et les lignes décisives) plutôt que de les lire toi-même, "+
			"trouve la cause, corrige en local, vérifie avec cairn-runner, ajoute la tâche et la preuve dans %s, "+
			"puis demande le push avec `attente: Prêt à pousser`.",
			"CI of PR #%d is failing (%s). The logs of the failing steps are in %s. "+
				"Have the cairn-runner subagent read them (it returns the failures and the decisive lines) rather than reading them yourself, "+
				"find the cause, fix it locally, check with cairn-runner, add the task and the proof in %s, "+
				"then ask for the push with `attente: Prêt à pousser`."), num, strings.Join(names, ", "), path, plan)
		_ = journal.Append(config.ChantiersDir(), key, "CI envoyée à l'agent")
		return doneMsg{text: fmt.Sprintf(i18n.T("Logs de CI envoyés à l'agent de %s.", "CI logs sent to %s's agent."), key), err: mux.Prompt(pane, prompt)}
	}
}

// sendComment forwards one entry of the PR conversation to the agent.
func (m Model) sendComment(i int) (tea.Model, tea.Cmd) {
	c := m.selected()
	if c == nil || m.thread == nil || i < 0 || i >= len(m.thread.Entries) {
		return m, nil
	}
	pane := agentPane(c)
	if pane == "" {
		m.say(fmt.Sprintf(i18n.T("Aucun agent sur %s : lance-en un (Planifier ou enter) avant de lui envoyer un retour.", "No agent on %s: start one (Plan or enter) before sending it feedback."), c.Key), nil)
		return m, nil
	}
	e := m.thread.Entries[i]
	where := e.Kind
	if e.Kind == "inline" {
		where = fmt.Sprintf(i18n.T("commentaire inline sur %s:%d", "inline comment on %s:%d"), e.Path, e.Line)
	}
	body := e.Body
	if len(body) > 6000 {
		body = body[:6000] + i18n.T("\n… (tronqué, voir la PR)", "\n… (truncated, see the PR)")
	}
	prompt := fmt.Sprintf(i18n.T("Retour sur la PR #%d, de %s (%s) :\n\n%s\n\n"+
		"Traite ce retour en local : ajoute-le comme tâche dans %s, corrige, ajoute la preuve, "+
		"puis demande le push avec `attente: Prêt à pousser`. Si tu n'es pas d'accord avec le retour, "+
		"explique pourquoi et mets la question sous « ## Questions » au lieu de corriger.",
		"Feedback on PR #%d, from %s (%s):\n\n%s\n\n"+
			"Handle this feedback locally: add it as a task in %s, fix it, add the proof, "+
			"then ask for the push with `attente: Prêt à pousser`. If you disagree with the feedback, "+
			"explain why and put the question under \"## Questions\" instead of fixing it."),
		m.thread.Number, e.Author, where, body, planPath(c))
	key := c.Key
	m.say(i18n.T("Envoi à l'agent…", "Sending to the agent…"), nil)
	return m, func() tea.Msg {
		_ = journal.Append(config.ChantiersDir(), key, "retour de "+e.Author+" envoyé à l'agent")
		return doneMsg{text: fmt.Sprintf(i18n.T("Retour de %s envoyé à l'agent de %s.", "Feedback from %s sent to %s's agent."), e.Author, key), err: mux.Prompt(pane, prompt)}
	}
}

// attach ties an agent of the shared checkout to a chantier by naming it after
// the ticket: cairn (and herdr's sidebar) then show it under that chantier.
func (m Model) attach(key string) (tea.Model, tea.Cmd) {
	a := m.selectedOther()
	if a == nil {
		return m, nil
	}
	name := mux.FreeName(strings.ToLower(key), m.snap.Agents)
	pane := a.PaneID
	return m, func() tea.Msg {
		err := mux.RenameAgent(pane, name)
		return doneMsg{text: fmt.Sprintf(i18n.T("Agent rattaché à %s (renommé %s).", "Agent attached to %s (renamed %s)."), key, name), err: err, refresh: true}
	}
}

type cleanedMsg struct {
	key  string
	keep string // why the chantier was left as is, "" once cleaned
	text string
	err  error
}

// cleanup is what happens to a shipped chantier: its linked worktree and
// herdr workspace (agents included) are removed and its plan archived. On its
// own it only runs when nothing can be lost: no uncommitted change, no commit
// missing from GitHub, no agent at work. force is you closing it by hand
// after seeing what goes. The main checkout is never touched. A chantier
// that is not shipped is one you abandon: the same cleanup, said as such.
func (m Model) cleanup(c *chantier.Chantier, force bool) tea.Cmd {
	key, wt := c.Key, c.Worktree
	linked := wt != "" && !c.Main
	abandon := c.Phase != chantier.Shipped
	for _, a := range c.Agents {
		if a.Status == "working" && !force {
			return func() tea.Msg {
				return cleanedMsg{key: key, keep: i18n.T("un agent y travaille", "an agent is working")}
			}
		}
	}
	var ws string
	for _, w := range m.allWorktrees() {
		if linked && filepath.Clean(w.Path) == filepath.Clean(wt) {
			ws = w.OpenWorkspaceID
		}
	}
	head := m.prs[key].HeadOid
	var repo string
	if p := m.projectOf(c); p != nil {
		repo = p.cfg.Repo
	}
	return func() tea.Msg {
		if linked {
			if !force && isDirty(wt) {
				return cleanedMsg{key: key, keep: i18n.T("changements non commités", "uncommitted changes")}
			}
			if !force && (unpushed(wt, head) || submodulesUnpushed(wt)) {
				return cleanedMsg{key: key, keep: i18n.T("commits absents de GitHub", "commits not on GitHub")}
			}
			// cairn has checked what could be lost, so git is told to remove
			// anyway: without it, git refuses any worktree with a submodule.
			// Read-only folders left by tools would stop it halfway.
			mux.MakeWritable(wt)
			var err error
			if ws != "" {
				err = mux.RemoveWorktree(ws, true)
			} else {
				var out []byte
				out, err = exec.Command("git", "-C", wt, "worktree", "remove", "--force", wt).CombinedOutput()
				if err != nil {
					err = fmt.Errorf("git worktree remove: %s", strings.TrimSpace(string(out)))
				}
			}
			// A removal stopped halfway leaves a folder git still lists:
			// finish it rather than leave it for you to delete by hand.
			if err != nil && repo != "" {
				if cerr := mux.ClearWorktree(repo, wt); cerr == nil {
					err = nil
					if ws != "" {
						_ = mux.CloseWorkspace(ws)
					}
				}
			}
			if err != nil {
				return cleanedMsg{key: key, keep: i18n.T("nettoyage impossible", "cleanup failed"), err: err}
			}
		}
		dir := config.ChantiersDir()
		if _, err := os.Stat(state.PathFor(dir, key)); err == nil || linked {
			_ = journal.Append(dir, key, map[bool]string{false: "rangé", true: "abandonné"}[abandon])
			if err := journal.Archive(dir, key); err != nil {
				return cleanedMsg{key: key, err: err}
			}
		}
		text := ""
		switch {
		case abandon && linked:
			text = key + mux.Words(i18n.T(" abandonné : worktree et espace herdr supprimés, plan archivé.", " abandoned: worktree and herdr workspace removed, plan archived."))
		case abandon:
			text = key + i18n.T(" abandonné : plan archivé.", " abandoned: plan archived.")
		case linked:
			text = key + mux.Words(i18n.T(" livré : worktree et espace herdr supprimés, plan archivé.", " shipped: worktree and herdr workspace removed, plan archived."))
		}
		return cleanedMsg{key: key, text: text}
	}
}

// unpushed reports commits of the worktree that GitHub does not have: none
// when HEAD is the merged PR's last commit (its branch may be deleted since),
// else none when every commit is on a remote branch.
func unpushed(dir, prHead string) bool {
	if out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output(); err == nil && prHead != "" && strings.TrimSpace(string(out)) == prHead {
		return false
	}
	out, err := exec.Command("git", "-C", dir, "rev-list", "--count", "HEAD", "--not", "--remotes").Output()
	return err != nil || strings.TrimSpace(string(out)) != "0"
}

// submodulesUnpushed reports commits of a submodule that no remote has:
// the worktree goes with its submodules, so would those commits.
func submodulesUnpushed(dir string) bool {
	out, err := exec.Command("git", "-C", dir, "submodule", "--quiet", "foreach", "--recursive",
		"git rev-list --count HEAD --not --remotes").Output()
	if err != nil {
		return true
	}
	for _, n := range strings.Fields(string(out)) {
		if n != "0" {
			return true
		}
	}
	return false
}

// closeRisk is what closing a chantier by hand would throw away.
type closeRisk struct {
	dirty    int // uncommitted files
	unpushed int // commits GitHub does not have
}

type closeRiskMsg struct {
	key  string
	risk closeRisk
}

// abandonable: a chantier not shipped that has something to put away, a plan
// or a worktree of its own. Its ticket and PR are left as they are.
func abandonable(c *chantier.Chantier) bool {
	return c != nil && c.Phase != chantier.Shipped && (c.State != nil || (c.Worktree != "" && !c.Main))
}

// openClose asks before closing a shipped chantier, or abandoning one you no
// longer take: worktree, herdr workspace and agents go, the plan is archived.
func (m Model) openClose() (tea.Model, tea.Cmd) {
	c := m.selected()
	if c == nil || (c.Phase != chantier.Shipped && !abandonable(c)) {
		m.say(i18n.T("Rien à fermer ni à abandonner : ce ticket n'a ni plan ni worktree.", "Nothing to close or abandon: this ticket has no plan and no worktree."), nil)
		return m, nil
	}
	m.overlay, m.closeKey, m.closeRisk = "close", c.Key, nil
	key, wt, head := c.Key, c.Worktree, m.prs[c.Key].HeadOid
	if wt == "" || c.Main {
		m.closeRisk = &closeRisk{}
		return m, nil
	}
	return m, func() tea.Msg {
		var r closeRisk
		if out, err := exec.Command("git", "-C", wt, "status", "--porcelain").Output(); err == nil && strings.TrimSpace(string(out)) != "" {
			r.dirty = len(strings.Split(strings.TrimSpace(string(out)), "\n"))
		}
		if unpushed(wt, head) {
			out, _ := exec.Command("git", "-C", wt, "rev-list", "--count", "HEAD", "--not", "--remotes").Output()
			fmt.Sscan(strings.TrimSpace(string(out)), &r.unpushed)
		}
		return closeRiskMsg{key: key, risk: r}
	}
}

// closeChantier closes the chantier the confirmation was about.
func (m Model) closeChantier() (tea.Model, tea.Cmd) {
	for _, c := range m.all {
		if c.Key == m.closeKey {
			m.busy = fmt.Sprintf(i18n.T("Fermeture de %s…", "Closing %s…"), c.Key)
			return m, m.cleanup(c, true)
		}
	}
	return m, nil
}

func isDirty(dir string) bool {
	out, _ := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	return len(strings.TrimSpace(string(out))) > 0
}
