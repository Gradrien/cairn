package tui

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"cairn/internal/chantier"
	"cairn/internal/i18n"
	"cairn/internal/journal"
	"cairn/internal/mux"
	"cairn/internal/progress"
	"cairn/internal/state"
)

// The detail pane leads with what is expected of you (the card), then shows
// the sections that matter for the phase first: questions while planning,
// the work while building, the side effects before a push, the merge
// checklist in review. Finished lists fold away.

// card says what the selected chantier is waiting for, with the buttons that do it.
type card struct {
	color   lipgloss.TerminalColor
	title   string
	since   string
	sub     string
	actions []button
	primary bool // the first action is what to do now
}

// lowerFirst lowers the first letter of a sentence put after a colon,
// leaving acronyms ("PR") alone.
func lowerFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 || len(s) <= n {
		return s
	}
	if r2, _ := utf8.DecodeRuneInString(s[n:]); unicode.IsUpper(r2) {
		return s
	}
	return string(unicode.ToLower(r)) + s[n:]
}

func (m Model) cardFor(c *chantier.Chantier) *card {
	s := c.State
	agent, comments, diff := m.act(c, "enter"), m.act(c, "c"), m.act(c, "d")
	reread := m.act(c, "d", i18n.T("Relire le diff", "Review the diff"))
	pr, hasPR := m.prs[c.Key]
	prOK := hasPR && pr.Err == "" && c.OpenPR() != nil
	since := ""
	if s != nil {
		since = progress.Elapsed(s.UpdatedAt)
		if since != "" {
			since = fmt.Sprintf(i18n.T("depuis %s", "for %s"), since)
		}
	}
	working := false
	for _, a := range c.Agents {
		working = working || a.Status == "working"
	}

	if m.handoffReady(c) {
		return &card{color: accent, title: i18n.T("Reprise écrite : un agent neuf peut prendre la suite", "Handoff written: a new agent can take over"),
			sub:     i18n.T("L'agent a écrit où il en est sous « ## Reprise » et s'est arrêté. Le nouvel agent part du plan, de la reprise et de git, avec un contexte léger.", "The agent wrote where it stands under \"## Reprise\" and stopped. The new agent starts from the plan, the handoff and git, with a light context."),
			actions: []button{m.act(c, "R"), agent, diff}, primary: true}
	}
	switch {
	case c.Phase == chantier.Shipped:
		sub := i18n.T("Rangement automatique en cours : worktree supprimé et plan archivé.", "Cleaning up on its own: worktree removed, plan archived.")
		if why := m.watch.keep[c.Key]; why != "" {
			sub = fmt.Sprintf(i18n.T("Gardé (%s) : ferme-le quand tu as vérifié.", "Kept (%s): close it once you checked."), why)
		}
		return &card{color: good, title: "✓ " + i18n.T("Livré", "Shipped"), sub: sub, primary: true, actions: []button{
			m.act(c, "x", i18n.T("Fermer le chantier", "Close the ticket")),
			reread,
			agent,
		}}
	case s != nil && (isPushWait(s.Waiting) || isPRWait(s.Waiting)):
		var sub []string
		if len(s.Tasks) > 0 {
			sub = append(sub, fmt.Sprintf(i18n.T("tâches %d/%d", "tasks %d/%d"), s.DoneCount(), len(s.Tasks)))
		}
		if n := len(s.SideEffects); n > 0 {
			sub = append(sub, fmt.Sprintf(i18n.T("effets de bord %d/%d vérifiés", "side effects %d/%d checked"), state.Count(s.SideEffects, true), n))
		}
		if n := len(s.ManualSteps); n > 0 {
			sub = append(sub, fmt.Sprintf(i18n.T("test à la main %d/%d", "manual test %d/%d"), state.Count(s.ManualSteps, true), n))
			if p := len(m.manualPending(c)); p > 0 {
				sub = append(sub, fmt.Sprintf(i18n.T("%d retour(s) à envoyer", "%d report(s) to send"), p))
			}
		}
		if g, ok := m.gits[c.Key]; ok && g.Ahead > 0 {
			sub = append(sub, plural(g.Ahead, i18n.T("commit prêt", "commit ready"), i18n.T("commits prêts", "commits ready")))
		}
		openPR := m.act(c, "P")
		if isPRWait(s.Waiting) {
			return &card{color: warn, title: "⚠ " + i18n.T("À toi : ouvrir la PR", "Your call: open the PR"), since: since,
				sub: strings.Join(sub, " · "), primary: true, actions: []button{openPR, reread, agent}}
		}
		return &card{color: warn, title: "⚠ " + i18n.T("À toi : pousser", "Your call: push"), since: since,
			sub: strings.Join(sub, " · "), primary: true, actions: []button{
				m.act(c, "a"),
				openPR,
				reread,
				agent,
			}}
	case s != nil && s.Relecture != "" && isReviewWait(s.Waiting):
		d := parseDraft(draftOf(c))
		return &card{color: warn, title: "⚠ " + i18n.T("À toi : relire le brouillon de relecture", "Your call: read the draft review"), since: since,
			sub:     fmt.Sprintf(i18n.T("%s · %d commentaire(s) · Poster l'envoie sur la PR", "%s · %d comment(s) · Post sends it to the PR"), d.verdictLabel(), len(d.Comments)),
			primary: true, actions: []button{m.act(c, "v", i18n.T("Poster la review", "Post the review")), diff, agent}}
	case s != nil && s.Waiting != "":
		var sub []string
		q := len(s.OpenQuestions())
		if q > 0 {
			sub = append(sub, plural(q, i18n.T("question ouverte à trancher", "open question to settle"), i18n.T("questions ouvertes à trancher", "open questions to settle")))
		}
		if n := len(s.Tasks); n > 0 && s.Phase == "plan" {
			sub = append(sub, plural(n, i18n.T("tâche", "task"), i18n.T("tâches", "tasks")))
		}
		if n := len(s.SideEffects); n > 0 {
			sub = append(sub, plural(n, i18n.T("effet de bord recensé", "side effect listed"), i18n.T("effets de bord recensés", "side effects listed")))
		}
		return &card{color: warn, title: "⚠ " + i18n.T("À toi : ", "Your call: ") + lowerFirst(s.Waiting), since: since,
			sub: strings.Join(sub, " · "), primary: true, actions: []button{
				m.act(c, "v"),
				m.act(c, "e"),
				diff,
				comments,
			}}
	case c.Waiting() != "":
		return &card{color: warn, title: "⚠ " + c.Waiting(), sub: i18n.T("Réponds-lui dans son pane.", "Answer it in its pane."),
			primary: true, actions: []button{agent}}
	case prOK && pr.Checks.Failed > 0:
		return &card{color: danger, title: fmt.Sprintf(i18n.T("✗ La CI casse : %s en échec", "✗ CI is broken: %s failing"), plural(pr.Checks.Failed, "check", "checks")),
			sub:     strings.Join(pr.Checks.FailedNames, " · ") + i18n.T(" · Corriger la CI envoie les logs en échec à l'agent", " · Fix CI sends the failing logs to the agent"),
			primary: true, actions: []button{m.act(c, "f"), comments, agent}}
	case prOK && pr.ReviewDecision == "CHANGES_REQUESTED":
		return &card{color: warn, title: fmt.Sprintf(i18n.T("⚠ Changements demandés sur la PR #%d", "⚠ Changes requested on PR #%d"), c.OpenPR().Number),
			sub:     i18n.T("Dans les commentaires, [→ agent] envoie un retour à l'agent.", "In the comments, [→ agent] sends feedback to the agent."),
			primary: true, actions: []button{comments, agent}}
	case c.ForReview && c.OpenPR() != nil && (s == nil || len(s.ManualSteps) == 0):
		sub := i18n.T("Tu n'as pas écrit cette PR : un agent à part la lit et liste les tests à faire à la main, que tu coches ici.",
			"You did not write this PR: an agent of its own reads it and lists the tests to do by hand, which you tick here.")
		if _, drafting := m.answered[reviewDraftKey(c.Key)]; drafting {
			sub = i18n.T("Un agent à part lit la PR et écrit les tests : ils s'affichent ici dans une à deux minutes.",
				"An agent of its own reads the PR and writes the tests: they show here in a minute or two.")
		}
		return &card{color: accent, title: i18n.T("› À relire : quoi tester à la main ?", "› To review: what to test by hand?"), sub: sub,
			actions: []button{m.act(c, "m"), m.act(c, "g", i18n.T("Relire la PR…", "Review the PR…")), comments, reread}}
	case prOK:
		checks, ready := m.readiness(c)
		var ok, missing []string
		for _, k := range checks {
			if k.ok {
				ok = append(ok, k.label)
			} else {
				missing = append(missing, k.label)
			}
		}
		if ready {
			return &card{color: good, title: fmt.Sprintf(i18n.T("✓ PR #%d prête à merger", "✓ PR #%d ready to merge"), c.OpenPR().Number),
				sub: strings.Join(ok, " · "), primary: true, actions: []button{comments}}
		}
		sub := ""
		if len(ok) > 0 {
			sub = i18n.T("déjà bon : ", "already fine: ") + strings.Join(ok, " · ")
		}
		return &card{color: line, title: i18n.T("○ En attente : ", "○ Waiting on: ") + strings.Join(missing, ", "), sub: sub,
			actions: []button{comments}}
	case c.Phase == chantier.ToPlan:
		return &card{color: dim, title: i18n.T("› Pas encore commencé", "› Not started yet"),
			sub: mux.Words(i18n.T("Planifier crée le worktree et son espace herdr, lance Claude et lui demande un plan à la taille du ticket. Un agent libre démarre pareil, sans plan : tu lui dis quoi faire.",
				"Plan creates the worktree and its herdr workspace, starts Claude and asks it for a plan sized to the ticket. A free agent starts the same way, with no plan: you tell it what to do.")),
			primary: true, actions: []button{m.act(c, "p"), m.act(c, "g")}}
	case working:
		sub := i18n.T("cairn remonte ce chantier en haut dès qu'il attend une décision.", "cairn moves this ticket to the top as soon as it waits for a decision.")
		at := ""
		if s != nil && len(s.Tasks) > 0 {
			at = fmt.Sprintf(i18n.T("tâche %d/%d", "task %d/%d"), min(len(s.Tasks), s.DoneCount()+1), len(s.Tasks))
		}
		return &card{color: line, title: i18n.T("◐ L'agent travaille : rien à faire pour toi", "◐ The agent is working: nothing for you to do"),
			since: at, sub: sub, actions: []button{m.act(c, "enter", i18n.T("Regarder l'agent", "Watch the agent"))}}
	case len(c.Agents) > 0 && c.Phase != chantier.Shipped:
		return &card{color: line, title: i18n.T("○ L'agent est inactif et ne demande rien", "○ The agent is idle and asks for nothing"),
			sub: i18n.T("Va voir où il en est, ou relance-le.", "See where it stands, or nudge it."), actions: []button{agent}}
	}
	return nil
}

// ── layout ──────────────────────────────────────────────────────────────────

type detail struct {
	lines    []string
	targets  []string // what a click on each line does, "" for nothing
	sections []int    // first line of each section, for [ and ]
	cardRow  int      // line of the card's buttons, -1 if none
	cardHits []hit    // the card's buttons, x relative to the pane
}

type detailBuilder struct {
	detail
	w int
}

func (b *detailBuilder) add(s ...string) {
	for _, l := range s {
		b.lines = append(b.lines, l)
		b.targets = append(b.targets, "")
	}
}

// addT adds lines that all do target when clicked.
func (b *detailBuilder) addT(target string, s ...string) {
	for _, l := range s {
		b.lines = append(b.lines, l)
		b.targets = append(b.targets, target)
	}
}

// section starts a section: "── Title count ───────── right".
func (b *detailBuilder) section(title, count string, right string) {
	b.add("", "") // more air between sections than inside one
	b.sections = append(b.sections, len(b.lines))
	head := sDim.Render("── ") + sSection.Render(title)
	if count != "" {
		head += " " + count
	}
	tail := ""
	if right != "" {
		tail = " " + sMuted.Render(right)
	}
	fill := b.w - lipgloss.Width(head) - lipgloss.Width(tail) - 1
	if fill < 2 {
		b.add(ansi.Truncate(head+tail, b.w, "…"))
		return
	}
	b.add(head + " " + sLine.Render(strings.Repeat("─", fill)) + tail)
}

// fold says whether section id of the selection shows folded.
func (m Model) unfolded(key, id string) bool {
	return m.unfold[key+":*"] || m.unfold[key+":"+id]
}

func (b *detailBuilder) card(cd *card, primary bool) {
	inner := b.w - 4
	title := lipgloss.NewStyle().Foreground(cd.color).Bold(true).Render(cd.title)
	if cd.color == line || cd.color == dim {
		title = sSoftBold.Render(cd.title)
	}
	content := []string{spread(title, sMuted.Render(cd.since), inner)}
	if cd.sub != "" {
		for _, l := range wrap(cd.sub, inner, "") {
			content = append(content, sSoft.Render(l))
		}
	}
	var row strings.Builder
	var hits []hit
	x := 2 // border and padding
	for i, bt := range cd.actions {
		if !bt.enabled {
			continue
		}
		r := renderButton(bt, false, primary && i == 0)
		w := lipgloss.Width(r)
		if x-2+w > inner {
			break
		}
		if row.Len() > 0 {
			row.WriteString(" ")
			x++
		}
		row.WriteString(r)
		hits = append(hits, hit{x, x + w, bt.key})
		x += w
	}
	content = append(content, row.String())
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cd.color).Padding(0, 1).Width(b.w - 2).
		Render(strings.Join(content, "\n"))
	b.add("")
	start := len(b.lines)
	b.addT("card", strings.Split(box, "\n")...)
	b.cardRow = start + len(content) // border row, then the content: the buttons are last
	b.cardHits = hits
}

// detailLayout renders the detail pane of the selection.
func (m Model) detailLayout(w int) detail {
	w = min(w, measure)
	b := &detailBuilder{w: w, detail: detail{cardRow: -1}}
	if a := m.selectedOther(); a != nil {
		b.add(sBold.Render(a.Label())+" "+agentIcon(a.Status)+" "+a.Status, "")
		b.add(hang(lbl(i18n.T("Titre", "Title")), a.Title, w)...)
		b.add(hang(lbl(i18n.T("Dossier", "Folder")), tilde(a.Dir()), w)...)
		b.add(lbl("Pane")+a.PaneID, "",
			sMuted.Render(i18n.T("Cet agent ne travaille sur aucun ticket connu.", "This agent works on no known ticket.")))
		if len(m.chantiers) > 0 {
			b.section(i18n.T("Rattacher à un chantier", "Attach to a ticket"), "", i18n.T("clic : l'agent prend le nom du ticket", "click: the agent takes the ticket's name"))
			for _, c := range m.chantiers {
				b.addT("attach:"+c.Key, hang("  "+sImg.Render("› "+c.Key)+" ", c.Title(), w)...)
			}
		}
		return b.detail
	}
	c := m.selected()
	if c == nil {
		b.add(m.statusLines(w)...)
		return b.detail
	}
	s := c.State

	// Title and ticket.
	title := wrap(c.Title(), w-len(c.Key)-2, "")
	b.add(sBold.Render(c.Key) + "  " + sBold.Render(title[0]))
	for _, l := range title[1:] {
		b.add(strings.Repeat(" ", len(c.Key)+2) + sBold.Render(l))
	}
	if c.Issue != nil {
		meta := []string{c.Issue.Status}
		if c.Issue.Priority != "" {
			meta = append(meta, c.Issue.Priority)
		}
		if c.Issue.Estimate != "" {
			meta = append(meta, c.Issue.Estimate)
		}
		src := c.Project
		if p := m.projectOf(c); p != nil && p.tr != nil {
			src = p.tr.Name()
			if len(m.projects) > 1 {
				src = p.cfg.Name + " · " + src
			}
		}
		var parts []string
		for _, s := range append([]string{src}, meta...) {
			if s != "" {
				parts = append(parts, s)
			}
		}
		b.add(sMuted.Render(strings.Join(parts, " · ")))
	}

	// What it waits for.
	if cd := m.cardFor(c); cd != nil {
		b.card(cd, cd.primary)
	}
	m.secNews(b, c)

	// Where it stands.
	b.add("")
	if c.Phase == chantier.ToPlan {
		b.add(lbl("Phase") + sSoftBold.Render(chantier.ToPlan.Label()))
	} else {
		var flow []string
		for _, p := range chantier.Flow {
			switch {
			case p < c.Phase:
				flow = append(flow, sGood.Render(p.Label()+" ✓"))
			case p == c.Phase:
				flow = append(flow, phaseStyle(p).Bold(true).Render(p.Label()+" ●"))
			default:
				flow = append(flow, sDim.Render(p.Label()))
			}
		}
		start := journal.PhaseSince(m.watch.history[c.Key])
		b.add(lbl("Phase") + strings.Join(flow, sDim.Render(" → ")) + sMuted.Render("  "+since(start)))
	}
	var activity []string
	if s != nil && !s.UpdatedAt.IsZero() {
		activity = append(activity, "plan "+progress.Ago(s.UpdatedAt))
	}
	if g, ok := m.gits[c.Key]; ok && g.Ahead > 0 && !g.LastAt.IsZero() {
		activity = append(activity, "commit "+progress.Ago(g.LastAt))
	}
	if len(activity) > 0 {
		b.add(lbl(i18n.T("Activité", "Activity")) + strings.Join(activity, sMuted.Render(" · ")))
	}
	for _, r := range m.statusRows(c) {
		b.add(lbl(r.label) + toneStyle(r.tone).Render(r.text) + sMuted.Render(r.note))
	}
	if s == nil && c.Phase != chantier.ToPlan {
		b.add("", sMuted.Render(i18n.T("Pas de plan cairn pour ce chantier : seuls le code et la PR sont suivis.", "No cairn plan for this ticket: only the code and the PR are tracked.")))
	}

	// The sections, in the order the phase calls for.
	for _, id := range m.sectionOrder(c) {
		m.section(b, c, id)
	}
	m.secHistory(b, c)
	m.secAgents(b, c)
	m.secCost(b, c)
	if s != nil {
		b.add("", sDim.Render(i18n.T("plan : ", "plan: ")+tilde(s.Path)))
		if p := s.Lint(); len(p) > 0 {
			b.add(sWarn.Render(fmt.Sprintf(i18n.T("⚠ %s : cairn sync les signale à l'agent", "⚠ %s: cairn sync reports them to the agent"),
				plural(len(p), i18n.T("point de forme dans le plan", "formatting issue in the plan"), i18n.T("points de forme dans le plan", "formatting issues in the plan")))))
		}
	}
	return b.detail
}

// statusRow is a labelled line under the phase: where the push and the PR stand.
type statusRow struct{ label, tone, text, note string }

func toneStyle(tone string) lipgloss.Style {
	switch tone {
	case "good":
		return sGood
	case "warn":
		return sWarn
	}
	return sMuted
}

func (m Model) statusRows(c *chantier.Chantier) []statusRow {
	s := c.State
	if s == nil {
		return nil
	}
	var out []statusRow
	switch {
	case m.prs[c.Key].State == "OPEN":
		out = append(out, statusRow{"Push", "good", i18n.T("libre", "free"), i18n.T(" : PR ouverte, la relecture se fait dessus", ": the PR is open, review happens there")})
	case m.pushValid(c) && s.PushCommit() == "":
		out = append(out, statusRow{"Push", "good", i18n.T("autorisé à ta demande", "allowed on your request"), i18n.T(" : le prochain push fixe le commit", ": the next push pins the commit")})
	case m.pushValid(c):
		out = append(out, statusRow{"Push", "good", fmt.Sprintf(i18n.T("autorisé pour %s", "allowed for %s"), shortSHA(s.PushCommit())), i18n.T(" : ce commit et ses nouvelles tentatives passent", ": this commit and its retries pass")})
	case s.PushAllowed():
		out = append(out, statusRow{"Push", "warn", fmt.Sprintf(i18n.T("nouveaux commits depuis l'autorisation (%s) : à réautoriser", "new commits since the allowance (%s): allow again"), shortSHA(s.PushCommit())), ""})
	case isPushWait(s.Waiting):
		out = append(out, statusRow{"Push", "warn", i18n.T("bloqué : l'agent attend ton feu vert", "blocked: the agent waits for your go-ahead"), ""})
	default:
		out = append(out, statusRow{"Push", "muted", i18n.T("bloqué jusqu'à ton feu vert, ici ou demandé dans le chat", "blocked until you allow it, here or by asking in the chat"), ""})
	}
	switch {
	case m.prs[c.Key].State == "OPEN" || c.OpenPR() != nil || c.Phase == chantier.Shipped:
	case s.PRAllowed():
		out = append(out, statusRow{"PR", "good", i18n.T("ouverture autorisée", "opening allowed"), i18n.T(" : l'agent l'ouvre", ": the agent opens it")})
	case isPRWait(s.Waiting):
		out = append(out, statusRow{"PR", "warn", i18n.T("l'agent attend ton feu vert pour l'ouvrir", "the agent waits for your go-ahead to open it"), ""})
	case c.Phase >= chantier.Build:
		out = append(out, statusRow{"PR", "muted", i18n.T("pas encore : Ouvrir la PR (P) quand tu veux", "not yet: Open the PR (P) when you want"), ""})
	}
	return out
}

// sectionOrder is the order the phase calls for: questions while planning,
// the work while building, the side effects before a push, the merge
// checklist in review. "pr+" is the PR with its merge checklist first.
func (m Model) sectionOrder(c *chantier.Chantier) []string {
	s := c.State
	_, prOpen := m.prs[c.Key]
	prOpen = prOpen && c.OpenPR() != nil
	if s != nil && s.Relecture != "" {
		return []string{"review", "manual", "pr", "code"}
	}
	switch {
	case s != nil && (isPushWait(s.Waiting) || isPRWait(s.Waiting)):
		return []string{"side", "manual", "how", "code", "proofs", "questions", "tasks", "goal", "approach", "pr"}
	case c.Phase <= chantier.Plan && s != nil && s.Waiting != "":
		// A plan to approve leads with its questions, then what it settled:
		// the goal and the approach, before the tasks that carry it out.
		return []string{"questions", "goal", "approach", "tasks", "side", "pr", "proofs", "code"}
	case prOpen || c.Phase == chantier.Review:
		return []string{"pr+", "questions", "manual", "how", "side", "code", "proofs", "tasks", "goal", "approach"}
	case c.Phase == chantier.Build:
		return []string{"questions", "tasks", "manual", "how", "proofs", "side", "goal", "approach", "code", "pr"}
	}
	return []string{"questions", "tasks", "side", "goal", "approach", "manual", "how", "proofs", "code", "pr"}
}

func (m Model) section(b *detailBuilder, c *chantier.Chantier, id string) {
	switch id {
	case "questions":
		m.secQuestions(b, c)
	case "tasks":
		m.secTasks(b, c)
	case "side":
		m.secSide(b, c)
	case "manual":
		m.secManual(b, c)
	case "how":
		m.secHow(b, c)
	case "review":
		m.secReview(b, c)
	case "code":
		m.secCode(b, c)
	case "proofs":
		m.secProofs(b, c)
	case "goal":
		m.secGoal(b, c)
	case "approach":
		m.secApproach(b, c)
	case "pr":
		m.secPR(b, c, false)
	case "pr+":
		m.secPR(b, c, true)
	case "history":
		m.secHistory(b, c)
	case "agents":
		m.secAgents(b, c)
	case "cost":
		m.secCost(b, c)
	case "news":
		m.secNews(b, c)
	}
}

// answerKey identifies an answered question across reloads of the plan.
func answerKey(key, question string) string { return key + "\x00" + question }

func (m Model) secQuestions(b *detailBuilder, c *chantier.Chantier) {
	if c.State == nil {
		return
	}
	qs := c.State.OpenQuestions()
	if len(qs) == 0 {
		return
	}
	b.section(i18n.T("Questions ouvertes", "Open questions"), sWarn.Render(fmt.Sprint(len(qs))), "")
	for i, q := range qs {
		if i > 0 {
			b.add("")
		}
		if reply, ok := m.answered[answerKey(c.Key, q.Text)]; ok {
			b.add(hang("  "+sGood.Render("✓")+" ", sMuted.Render(plainMD(q.Text)), b.w)...)
			b.add(hang("    "+sGood.Render(i18n.T("↳ envoyé à l'agent : ", "↳ sent to the agent: ")), reply, b.w)...)
			continue
		}
		active := m.answerQ == q.Text
		text := md(q.Text, sBold)
		if !active {
			// Non-breaking: the link never wraps away from its arrow.
			text += "  " + sKey.Render(strings.ReplaceAll(i18n.T("› répondre", "› answer"), " ", "\u00a0"))
		}
		b.addT(fmt.Sprintf("answer:%d", i), hang("  "+sWarn.Render("?")+" ", text, b.w)...)
		for _, it := range q.Body {
			b.add(bodyLines(it, "    ", b.w)...)
		}
		n := len(q.Options)
		for j, o := range q.Options {
			cur := active && !m.answerFree && m.answerOpt == j
			mark, txt := "  ", md(o.Text, lipgloss.NewStyle())
			if cur {
				mark, txt = sKey.Render("›")+" ", md(o.Text, sBold)
			}
			if j == q.Recommended {
				txt += "  " + sGood.Render(i18n.T("★ recommandé", "★ recommended"))
			}
			b.addT(fmt.Sprintf("answeropt:%d:%d", i, j), hang("    "+mark+sKey.Render("("+o.Key+")")+" ", txt, b.w)...)
		}
		if q.Recommendation != "" {
			b.add(hang("      "+sMuted.Render("★")+" ", md(q.Recommendation, sMuted), b.w)...)
		}
		if !active {
			continue
		}
		if n > 0 {
			mark, txt := "  ", sMuted.Render(i18n.T("✎ Autre réponse, ou une question pour l'agent…", "✎ Another answer, or a question for the agent…"))
			if m.answerOpt >= n || m.answerFree {
				mark, txt = sKey.Render("›")+" ", i18n.T("✎ Autre réponse, ou une question pour l'agent…", "✎ Another answer, or a question for the agent…")
			}
			b.addT(fmt.Sprintf("answeropt:%d:%d", i, n), "    "+mark+txt)
		}
		if m.answerFree {
			b.add(m.answerBox(b.w, n > 0)...)
		} else {
			b.add("      " + sKey.Render("↑↓") + sMuted.Render(i18n.T(" choisir   ", " choose   ")) + sKey.Render("↵") +
				sMuted.Render(i18n.T(" envoyer à l'agent   ", " send to the agent   ")) + sKey.Render("esc") + sMuted.Render(i18n.T(" annuler", " cancel")))
		}
	}
}

// bodyLines renders what the plan writes under an item: sub-items with a
// bullet by depth, paragraphs, code. base is the item's text column.
func bodyLines(it state.Item, base string, w int) []string {
	indent := base + strings.Repeat("  ", it.Depth)
	switch {
	case it.Code:
		return hang(indent+"  ", sMuted.Render(strings.TrimRight(it.Text, " ")), w)
	case it.Plain:
		return hang(indent, md(it.Text, sSoft), w)
	}
	return hang(indent+sMuted.Render(approachBullets[min(it.Depth, 2)])+" ", md(it.Text, sSoft), w)
}

func (m Model) secTasks(b *detailBuilder, c *chantier.Chantier) {
	s := c.State
	if s == nil || len(s.Tasks) == 0 {
		return
	}
	done, doing := state.Count(s.Tasks, true), state.Count(s.Tasks, false)
	count := sMuted.Render(fmt.Sprintf("%d/%d", done, len(s.Tasks)))
	if done == len(s.Tasks) {
		count = sGood.Render(fmt.Sprintf("%d/%d", done, len(s.Tasks)))
	}
	right := ""
	if doing > 0 {
		right = fmt.Sprintf(i18n.T("%d en cours", "%d in progress"), doing)
	}
	b.section(i18n.T("Tâches", "Tasks"), count+" "+bar(done, doing, len(s.Tasks), 16), right)
	// Once the build started, finished tasks fold away under one line.
	fold := c.Phase >= chantier.Build && done > 0 && !m.unfolded(c.Key, "tasks")
	for _, t := range s.Tasks {
		if !(fold && t.Done) {
			b.add(hang("  "+taskIcon(t)+" ", md(t.Text, lipgloss.NewStyle()), b.w)...)
			for _, it := range t.Body {
				b.add(bodyLines(it, "    ", b.w)...)
			}
		}
	}
	switch {
	case fold:
		b.addT("fold:tasks", "  "+sGood.Render("✓")+" "+sMuted.Render(plural(done, i18n.T("tâche faite", "task done"), i18n.T("tâches faites", "tasks done")))+"  "+sKey.Render(i18n.T("› afficher", "› show")))
	case c.Phase >= chantier.Build && done > 0:
		b.addT("fold:tasks", "  "+sKey.Render(i18n.T("‹ replier les tâches faites", "‹ fold the done tasks")))
	}
}

func (m Model) secSide(b *detailBuilder, c *chantier.Chantier) {
	s := c.State
	if s == nil {
		return
	}
	if len(s.SideEffects) == 0 {
		if c.Phase >= chantier.Build && !c.ForReview {
			b.add("", sWarn.Render(i18n.T("Effets de bord : aucun recensé dans le plan", "Side effects: none listed in the plan")))
		}
		return
	}
	done := state.Count(s.SideEffects, true)
	st := sMuted
	if done < len(s.SideEffects) && (c.Phase >= chantier.Build || isPushWait(s.Waiting)) {
		st = sWarn
	} else if done == len(s.SideEffects) {
		st = sGood
	}
	right := ""
	if done < len(s.SideEffects) {
		right = i18n.T("clic : cocher ce que tu as vérifié", "click: tick what you checked")
	}
	b.section(i18n.T("Effets de bord", "Side effects"), st.Render(fmt.Sprintf(i18n.T("%d/%d vérifiés", "%d/%d checked"), done, len(s.SideEffects))), right)
	// Unchecked first: they are what is left to do. A click ticks one in the
	// plan, when you verified the behaviour yourself; another unticks it.
	for _, pass := range []bool{false, true} {
		for i, t := range s.SideEffects {
			if t.Done == pass {
				b.addT(fmt.Sprintf("side:%d", i), hang("  "+taskIcon(t)+" ", md(t.Text, lipgloss.NewStyle()), b.w)...)
				for _, it := range t.Body {
					b.addT(fmt.Sprintf("side:%d", i), bodyLines(it, "    ", b.w)...)
				}
			}
		}
	}
}

// secManual is the agent's protocol to try the change by hand: what to set
// up, then each step with what to check. A click ticks a step in the plan.
func (m Model) secManual(b *detailBuilder, c *chantier.Chantier) {
	s := c.State
	if (s == nil || len(s.ManualSteps) == 0 && len(s.ManualSetup) == 0) && m.reviewTestsButton(c).enabled {
		b.section(i18n.T("Tester à la main", "Manual test"), "", "")
		b.addT("reviewtests", "  "+sImg.Render(i18n.T("› Lister les tests à faire pour cette relecture", "› List the tests to do for this review"))+sMuted.Render(i18n.T("  (clic ou m)", "  (click or m)")))
		return
	}
	if s == nil {
		return
	}
	if len(s.ManualSteps) == 0 && len(s.ManualSetup) == 0 {
		if c.Phase >= chantier.Build {
			b.add("", sMuted.Render(i18n.T("Tester à la main : pas encore de protocole dans le plan", "Manual test: no protocol in the plan yet")))
		}
		return
	}
	done, n := state.Count(s.ManualSteps, true), len(s.ManualSteps)
	pending := m.manualPending(c)
	count, right := "", ""
	if n > 0 {
		st := sMuted
		if done == n {
			st = sGood
		}
		count = st.Render(fmt.Sprintf("%d/%d", done, n))
		ko := 0
		for _, t := range s.ManualSteps {
			if m.manual.get(manualKey(c.Key, t.Text)).KO && !t.Done {
				ko++
			}
		}
		if ko > 0 {
			count += " " + sErr.Render(fmt.Sprintf("· %d ✗", ko))
		}
		right = i18n.T("clic sur une étape : ✓ ✗ ou note", "click a step: ✓ ✗ or note")
	}
	if st, ok := m.testOf(c); ok && st.Key == c.Key {
		right = sGood.Render(fmt.Sprintf(i18n.T("en test dans %s", "under test in %s"), m.projectOf(c).cfg.Name))
	} else if m.testButton(c).enabled && done < n {
		right = i18n.T("h : tester dans ton dépôt", "h: test in your checkout")
	}
	b.section(i18n.T("Tester à la main", "Manual test"), count, right)
	for _, l := range s.ManualSetup {
		b.add(hang("  "+sMuted.Render("·")+" ", md(l, sSoft), b.w)...)
	}
	if len(s.ManualSetup) > 0 && n > 0 {
		b.add("")
	}
	send := i18n.T("envoyer à l'agent", "send to the agent")
	if c.ForReview {
		send = i18n.T("noter sous l'étape, pour ta relecture", "note under the step, for your review")
	}
	const in = "        " // under the step's text
	for i, t := range s.ManualSteps {
		id := manualKey(c.Key, t.Text)
		d := m.manual.get(id)
		ko := d.KO && !t.Done
		sent, wasSent := m.answered[id]
		target := fmt.Sprintf("manual:%d", i)
		open := m.manualSel == id
		icon, text := sDim.Render("○"), md(t.Text, lipgloss.NewStyle())
		switch {
		case t.Done:
			icon, text = sGood.Render("✓"), md(t.Text, sMuted)
		case ko:
			icon = sErr.Bold(true).Render("✗")
		case wasSent:
			icon = sErr.Render("↑")
		}
		num := sDim.Render(fmt.Sprintf("%2d.", i+1))
		if open {
			num = sKey.Render(fmt.Sprintf("%2d.", i+1))
		}
		start := len(b.lines)
		b.addT(target, hang("  "+icon+" "+num+" ", text, b.w)...)
		for _, it := range t.Body {
			b.addT(target, bodyLines(it, in, b.w)...)
		}
		if d.Note != "" && !(open && m.manualAsk) {
			st := lipgloss.NewStyle().Foreground(warn)
			if ko {
				st = sErr
			}
			b.addT(fmt.Sprintf("manual-note:%d", i), hang(in+st.Render("✎ "), d.Note+sDim.Render(i18n.T("  · pas encore envoyée", "  · not sent yet")), b.w)...)
		}
		if wasSent && !t.Done && !d.pending() {
			b.add(hang(in+sMuted.Render(i18n.T("↳ envoyé à l'agent : ", "↳ sent to the agent: ")), sMuted.Render(sent), b.w)...)
		}
		if open {
			if m.manualAsk {
				b.add(m.manualBox(b.w, ko)...)
			} else {
				m.manualActions(b, i, t.Done, ko, d, send)
			}
		}
		if len(b.lines)-start > 1 && i < n-1 {
			b.add("") // air after a step that takes more than a line
		}
	}
	if len(pending) > 0 {
		b.add("")
		label := fmt.Sprintf(i18n.T("› ↑ tout envoyer à l'agent (%d)", "› ↑ send it all to the agent (%d)"), len(pending))
		hint := i18n.T("  un seul message, avec tes notes", "  one message, with your notes")
		if c.ForReview {
			label = fmt.Sprintf(i18n.T("› ✎ tout noter sous les étapes (%d)", "› ✎ note it all under the steps (%d)"), len(pending))
			hint = i18n.T("  pour ta relecture", "  for your review")
		}
		b.addT("manual-sendall", "  "+sKey.Render(label)+sMuted.Render(hint))
	}
}

// manualActions draws what a click on a step offers, one per line.
func (m Model) manualActions(b *detailBuilder, i int, done, ko bool, d manualDraft, send string) {
	const in = "        "
	act := func(kind string, st lipgloss.Style, label, hint string) {
		b.addT(fmt.Sprintf("%s:%d", kind, i), in+st.Render("› "+label)+sMuted.Render("  "+hint))
	}
	if !done {
		act("manual-ok", sGood, i18n.T("✓ ça marche", "✓ it works"), i18n.T("coché dans le plan", "ticked in the plan"))
	}
	if !ko {
		act("manual-ko", sErr, i18n.T("✗ ça ne marche pas", "✗ it does not work"), i18n.T("gardé ici, avec ce que tu vois", "kept here, with what you see"))
	}
	if done || ko {
		act("manual-reset", sMuted, i18n.T("↺ pas encore testé", "↺ not tested yet"), "")
	}
	note := i18n.T("✎ laisser une note", "✎ leave a note")
	if d.Note != "" {
		note = i18n.T("✎ modifier la note", "✎ edit the note")
	}
	act("manual-note", lipgloss.NewStyle().Foreground(warn), note, i18n.T("sans l'envoyer", "without sending it"))
	if d.Note != "" || ko {
		act("manual-send", sKey, i18n.T("↑ envoyer cette étape", "↑ send this step"), send)
	}
}

func (m Model) secGoal(b *detailBuilder, c *chantier.Chantier) {
	s := c.State
	if s == nil || len(s.Summary) == 0 {
		return
	}
	b.section(i18n.T("Objectif", "Goal"), "", "")
	lines := wrap(md(strings.Join(s.Summary, " "), lipgloss.NewStyle()), b.w, "  ")
	if len(lines) > 3 && !m.unfolded(c.Key, "goal") {
		b.add(lines[:2]...)
		b.addT("fold:goal", "  "+sMuted.Render("…")+" "+sKey.Render(fmt.Sprintf(i18n.T("› tout lire (%d lignes)", "› read it all (%d lines)"), len(lines))))
		return
	}
	b.add(lines...)
	if len(lines) > 3 {
		b.addT("fold:goal", "  "+sKey.Render(i18n.T("‹ replier", "‹ fold")))
	}
}

// measure is the widest the detail pane's text runs: past it, lines get too
// long to follow from one end to the next.
const measure = 104

// secApproach shows "## Approche": in full while the plan waits for approval,
// folded once the work is under way (it is then a reference). Each top-level
// point gets air above it and its label ("Choix :") in bold, so a long
// approach reads point by point; sub-points sit indented under theirs.
func (m Model) secApproach(b *detailBuilder, c *chantier.Chantier) {
	s := c.State
	if s == nil || len(s.Approach) == 0 {
		return
	}
	top := 0
	for _, it := range s.Approach {
		if it.Depth == 0 {
			top++
		}
	}
	b.section(i18n.T("Approche", "Approach"), "", "")
	if c.Phase >= chantier.Build && !m.unfolded(c.Key, "approach") {
		b.addT("fold:approach", "  "+sMuted.Render(plural(top, i18n.T("point", "item"), i18n.T("points", "items")))+"  "+sKey.Render(i18n.T("› afficher", "› show")))
		return
	}
	for i, it := range s.Approach {
		if it.Depth == 0 && i > 0 {
			b.add("")
		}
		b.add(approachLines(it, b.w)...)
	}
	if c.Phase >= chantier.Build {
		b.add("")
		b.addT("fold:approach", "  "+sKey.Render(i18n.T("‹ replier", "‹ fold")))
	}
}

var (
	approachBullets = []string{"•", "◦", "·"}
	numbered        = regexp.MustCompile(`^(\d+[.)])\s+(.*)$`)
)

// approachLines renders one point: its bullet by depth, then its text, with
// a leading "**label**" in bold.
func approachLines(it state.Item, w int) []string {
	label, rest := "", it.Text
	if strings.HasPrefix(rest, "**") {
		if end := strings.Index(rest[2:], "**"); end > 0 {
			label, rest = rest[2:2+end], rest[4+end:]
		}
	}
	bullet := approachBullets[min(it.Depth, 2)]
	if m := numbered.FindStringSubmatch(rest); m != nil && label == "" {
		bullet, rest = m[1], m[2] // a numbered point keeps its number as bullet
	}
	prefix := strings.Repeat("  ", it.Depth+1) + sMuted.Render(bullet) + " "
	if it.Plain || it.Code {
		prefix = strings.Repeat("  ", it.Depth+2)
	}
	text := md(rest, lipgloss.NewStyle())
	if label != "" {
		text = md(label, sBold) + text
	}
	return hang(prefix, text, w)
}

func (m Model) secProofs(b *detailBuilder, c *chantier.Chantier) {
	s := c.State
	if s == nil || len(s.Proofs) == 0 {
		return
	}
	b.section(i18n.T("Preuves", "Proofs"), sMuted.Render(fmt.Sprint(len(s.Proofs))), "")
	for _, p := range s.Proofs {
		if f := imagePath(p); f != "" {
			b.addT("img:"+f, hang("  "+sImg.Render("[img]")+" ", p, b.w)...)
			continue
		}
		b.add(hang("  • ", p, b.w)...)
	}
}

func (m Model) secCode(b *detailBuilder, c *chantier.Chantier) {
	if c.Worktree == "" {
		return
	}
	b.section("Code", "", "")
	if g, ok := m.gits[c.Key]; ok {
		if g.Err != "" {
			b.add("  " + sErr.Render(g.Err))
		} else {
			line := sMuted.Render(i18n.T("aucun commit sur la branche", "no commit on the branch"))
			if g.Ahead > 0 {
				line = plural(g.Ahead, "commit", "commits") + " · " + plural(g.Files, i18n.T("fichier", "file"), i18n.T("fichiers", "files")) + " " +
					sGood.Render(fmt.Sprintf("+%d", g.Added)) + " " + sErr.Render(fmt.Sprintf("−%d", g.Removed))
			}
			if g.Uncommitted > 0 && !c.Main {
				line += sWarn.Render(" · " + plural(g.Uncommitted, i18n.T("changement non commité", "uncommitted change"), i18n.T("changements non commités", "uncommitted changes")))
			}
			b.add("  " + line)
			if c.Main {
				// The shared checkout's changes belong to whatever else runs there.
				note := i18n.T("dans le dépôt principal, partagé : cairn n'y touche pas", "in the shared main checkout: cairn leaves it alone")
				if g.Uncommitted > 0 {
					note += fmt.Sprintf(i18n.T(" (%d changements non commités, pas forcément de ce ticket)", " (%d uncommitted changes, not necessarily this ticket's)"), g.Uncommitted)
				}
				b.add(hang("  ", sMuted.Render(note), b.w)...)
			}
			if g.Ahead > 0 && g.LastSubject != "" {
				b.add(hang("  "+sMuted.Render(i18n.T("dernier : ", "last: ")), g.LastSubject, b.w)...)
			}
		}
	} else {
		b.add("  " + sMuted.Render(i18n.T("lecture…", "reading…")))
	}
	b.add(hang("  "+sMuted.Render(i18n.T("branche ", "branch  ")), c.Branch, b.w)...)
	b.add(hang("  "+sMuted.Render(i18n.T("dossier ", "folder  ")), tilde(c.Worktree), b.w)...)
}

// secPR shows the pull request; with checklist, the merge checklist leads,
// one check per line.
func (m Model) secPR(b *detailBuilder, c *chantier.Chantier, checklist bool) {
	last := c.LastPR()
	if last == nil {
		return
	}
	pr := *last
	info, ok := m.prs[c.Key]
	if checklist && ok && info.Err == "" {
		if checks, ready := m.readiness(c); len(checks) > 0 {
			verdict := sMuted.Render(i18n.T("pas encore", "not yet"))
			if ready {
				verdict = sGood.Bold(true).Render(i18n.T("oui", "yes"))
			}
			b.section(i18n.T("Prêt à merger ?", "Ready to merge?"), verdict, "")
			for _, k := range checks {
				switch {
				case k.ok:
					b.add("  " + sGood.Render("✓") + " " + k.label)
				case k.label == "CI" && info.Checks.Failed > 0:
					b.add("  " + sErr.Render("✗") + " " + k.label + sErr.Render(" · "+strings.Join(info.Checks.FailedNames, ", ")))
				default:
					b.add("  " + sDim.Render("○") + " " + k.label)
				}
			}
		}
	}
	b.section(fmt.Sprintf("PR #%d", pr.Number), "", "")
	switch {
	case ok && info.Err == "":
		b.add("  " + prLine(info))
		if len(info.Checks.FailedNames) > 0 {
			b.add(hang("  "+sErr.Render("✗ "), strings.Join(info.Checks.FailedNames, ", "), b.w)...)
			b.addT("fixci", "  "+sImg.Render(i18n.T("› Corriger la CI", "› Fix CI"))+sMuted.Render(i18n.T("  (clic ou f : les logs en échec partent à l'agent)", "  (click or f: the failing logs go to the agent)")))
		}
		if !checklist {
			if checks, ready := m.readiness(c); len(checks) > 0 {
				var parts []string
				for _, k := range checks {
					if k.ok {
						parts = append(parts, sGood.Render("✓ "+k.label))
					} else {
						parts = append(parts, sDim.Render("○ ")+sMuted.Render(k.label))
					}
				}
				verdict := sMuted.Render(i18n.T("pas encore prêt à merger", "not ready to merge yet"))
				if ready {
					verdict = sGood.Bold(true).Render(i18n.T("prêt à merger", "ready to merge"))
				}
				b.add("  "+verdict, "  "+strings.Join(parts, sMuted.Render(" · ")))
			}
		}
	case ok:
		b.add("  " + pr.State + sMuted.Render(" · "+info.Err))
	default:
		b.add("  " + pr.State + sMuted.Render(i18n.T(" · lecture…", " · reading…")))
	}
	b.addT("comments", "  "+sImg.Render(i18n.T("› Commentaires et images", "› Comments and images"))+sMuted.Render(i18n.T("  (clic ou c)", "  (click or c)")))
}

func (m Model) secHistory(b *detailBuilder, c *chantier.Chantier) {
	if events := m.watch.history[c.Key]; len(events) > 0 {
		b.section(i18n.T("Historique", "History"), "", "")
		b.add(historyLines(events, 6)...)
	}
}

func (m Model) secAgents(b *detailBuilder, c *chantier.Chantier) {
	if len(c.Agents) == 0 {
		return
	}
	b.section("Agents", "", i18n.T("clic pour y aller", "click to go there"))
	for _, a := range c.Agents {
		b.addT("pane:"+a.PaneID, hang("  "+agentIcon(a.Status)+" "+sBold.Render(a.Label())+sMuted.Render(" "+a.Status+" · "), a.Title, b.w)...)
	}
	if l := m.contextLine(c); l != "" {
		b.add(ansi.Truncate(l, b.w, "…"))
	}
	for _, l := range m.lastActions(c) {
		b.add(ansi.Truncate(l, b.w, "…"))
	}
}

func (m Model) statusLines(w int) []string {
	var b []string
	if m.localErr != nil {
		b = append(b, sErr.Render(trunc(m.localErr.Error(), w)))
	}
	for _, p := range m.projects {
		if p.err != nil {
			b = append(b, sErr.Render(trunc(p.cfg.Name+" : "+p.err.Error(), w)))
		}
	}
	return b
}

// detailTop is the first line shown of a detail of n lines in h rows.
func (m Model) detailTop(n, h int) int { return min(m.scroll, max(0, n-h)) }

// detailView draws d, a detail already laid out at width w, in h rows.
func (m Model) detailView(d detail, w, h int) string {
	top := m.detailTop(len(d.lines), h)
	lines := d.lines[top:]
	if len(lines) > h {
		more := len(d.lines) - top - h + 1
		lines = append([]string(nil), lines[:h]...)
		lines[h-1] = sMuted.Render(fmt.Sprintf(i18n.T("  ↓ %d lignes de plus · espace", "  ↓ %d more lines · space"), more))
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = ansi.Truncate(l, w, "…") // never let a line wrap
	}
	return lipgloss.NewStyle().Width(w).Height(h).MaxHeight(h).Render(strings.Join(out, "\n"))
}

// scrollDetail moves the detail by delta lines, within bounds.
func (m *Model) scrollDetail(delta int) {
	d := m.detailLayout(m.detailWidth())
	h := m.bodyHeight()
	m.scroll = max(0, min(m.detailTop(len(d.lines), h)+delta, len(d.lines)-h))
}

// jumpSection scrolls to the next (dir 1) or previous (dir -1) section.
func (m *Model) jumpSection(dir int) {
	d := m.detailLayout(m.detailWidth())
	h := m.bodyHeight()
	top := m.detailTop(len(d.lines), h)
	target := -1
	for _, s := range d.sections {
		if dir > 0 && s > top+1 && target < 0 {
			target = s - 1
		}
		if dir < 0 && s-1 < top {
			target = s - 1
		}
	}
	if dir < 0 && target < 0 {
		target = 0
	}
	if target >= 0 {
		m.scroll = max(0, min(target, len(d.lines)-h))
	}
}
