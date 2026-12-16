package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	xansi "github.com/charmbracelet/x/ansi"

	"cairn/internal/chantier"
	"cairn/internal/config"
	"cairn/internal/i18n"
	"cairn/internal/journal"
	"cairn/internal/mux"
	"cairn/internal/state"
	"cairn/internal/tracker"
)

// Reviews: the job is not only shipping, it is also reviewing the others'
// pull requests. The "Relectures" tab of the new ticket screen (w, or ctrl+r
// there) lists the open PRs that are not yours, those that ask for your
// review first. Picking one makes a review chantier: a worktree on the PR's
// last commit, an agent that writes a draft review in <KEY>.review.md and
// waits; once you approve it, cairn posts it on the PR and puts the chantier
// away.

type reviewListMsg struct {
	project int
	prs     []tracker.ReviewPR
	err     error
}

// openReviews opens the new ticket screen on its "Relectures" tab.
func (m Model) openReviews() (tea.Model, tea.Cmd) {
	next, cmd := m.openPick()
	nm := next.(Model)
	if nm.pick == nil {
		return nm, cmd
	}
	nm.pick.reviews = true
	return nm, nm.pickLoad()
}

func (m Model) reviewLoad() tea.Cmd {
	p := m.pickProject()
	m.pick.prs, m.pick.prErr = nil, nil
	if p == nil {
		m.pick.loading = false
		return nil
	}
	m.pick.loading = true
	repo, idx := p.cfg.Repo, m.pick.project
	return func() tea.Msg {
		prs, err := tracker.ReviewablePRs(repo)
		return reviewListMsg{project: idx, prs: prs, err: err}
	}
}

// onReviewList keeps the PRs that are not already reviewed here.
func (m Model) onReviewList(msg reviewListMsg) Model {
	if m.pick == nil || !m.pick.reviews || msg.project != m.pick.project {
		return m
	}
	m.pick.loading, m.pick.prErr, m.pick.prs = false, msg.err, nil
	reviewed := map[string]bool{}
	for _, c := range m.chantiers {
		if c.State != nil && c.State.Relecture != "" && c.Worktree != "" {
			reviewed[c.State.Relecture] = true
		}
	}
	for _, pr := range msg.prs {
		if !reviewed[pr.URL] {
			m.pick.prs = append(m.pick.prs, pr)
		}
	}
	return m
}

func reviewMeta(pr tracker.ReviewPR) string {
	meta := "@" + pr.Author
	if pr.Requested {
		meta = i18n.T("ta review est demandée", "your review is requested") + " · " + meta
	}
	if pr.Draft {
		meta += " · " + i18n.T("brouillon", "draft")
	}
	return meta
}

func (m Model) reviewRows() ([]string, []int) {
	p := m.pick
	var lines []string
	var owners []int
	for i, pr := range p.prs {
		mark := "  "
		if pr.Requested {
			mark = sWarn.Render("● ")
		}
		rows := hang(mark+sBold.Render(fmt.Sprintf("#%d", pr.Number))+"  ", pr.Title+"  "+sMuted.Render(reviewMeta(pr)), m.width)
		for _, l := range rows {
			switch {
			case i == p.cursor:
				l = sSel.Width(m.width).Render(xansi.Strip(l))
			case i == p.hover:
				l = sHover.Width(m.width).Render(xansi.Strip(l))
			}
			lines = append(lines, l)
			owners = append(owners, i)
		}
	}
	return lines, owners
}

func (m Model) reviewPickView() string {
	p := m.pick
	head := sKey.Render(backLabel()) + "   " + sTitle.Render(i18n.T("Relire une PR", "Review a PR"))
	proj := m.pickProject()
	if proj != nil && len(m.projects) > 1 {
		head += sMuted.Render(" · ") + sBold.Render(proj.cfg.Name) + sDim.Render(i18n.T("  (tab : autre projet)", "  (tab: other project)"))
	}
	lines := []string{
		sMuted.Render(mux.Words(i18n.T("  Entrée lance la relecture : worktree sur le dernier commit de la PR, espace herdr, agent qui écrit un brouillon. Rien ne part sur GitHub avant ta validation.",
			"  Enter starts the review: worktree on the PR's last commit, herdr workspace, an agent that writes a draft. Nothing goes to GitHub before you approve."))),
		sMuted.Render(i18n.T("  ctrl+r : revenir aux tickets.", "  ctrl+r: back to tickets.")),
		"",
		sHeader.Render(i18n.T("PR ouvertes des autres", "Others' open PRs")),
	}
	switch {
	case p.loading:
		lines = append(lines, sMuted.Render(i18n.T("  Chargement…", "  Loading…")))
	case p.prErr != nil:
		lines = append(lines, sErr.Render("  "+p.prErr.Error()))
	case len(p.prs) == 0:
		lines = append(lines, sMuted.Render(i18n.T("  Aucune PR à relire.", "  No PR to review.")))
	}
	rows, _ := m.reviewRows()
	lines = append(lines, rows...)
	bodyH := m.bodyHeight()
	if len(lines) > bodyH {
		lines = lines[:bodyH]
	}
	for i, l := range lines {
		lines[i] = xansi.Truncate(l, m.width, "…")
	}
	body := lipgloss.NewStyle().Width(m.width).Height(bodyH).MaxHeight(bodyH).Render(strings.Join(lines, "\n"))
	return head + "\n" + m.viewFlash() + "\n" + body + "\n\n" + m.viewFooter()
}

// startReview makes the review chantier of a pull request: worktree on its
// last commit (forks included: GitHub keeps every PR under refs/pull), state
// file, agent asked for a draft. The ticket is neither taken nor moved.
func (m Model) startReview(p *project, pr tracker.ReviewPR) (tea.Model, tea.Cmd) {
	m.view = ""
	if p == nil {
		return m, nil
	}
	cfg, agents := p.cfg, m.snap.Agents
	key := chantier.ReviewKey(cfg.Key, pr.Number, pr.Branch, pr.Title)
	for i, c := range m.chantiers {
		if c.Key != key {
			continue
		}
		m.cursor = i
		if c.Worktree != "" && !c.Main {
			m.say(key+i18n.T(" a déjà son worktree : enter pour y aller.", " already has its worktree: enter to go there."), nil)
			return m, nil
		}
		if c.State != nil && c.State.Relecture == "" {
			m.say("", fmt.Errorf(i18n.T("%s est déjà un chantier à toi : la relecture ne peut pas prendre sa place.", "%s is already a ticket of yours: the review cannot take its place."), key))
			return m, nil
		}
	}
	lower := strings.ToLower(key)
	branch := "cairn-review/" + lower
	remote := fmt.Sprintf("refs/remotes/origin/pr/%d", pr.Number)
	path := filepath.Join(cfg.WorktreeParent, filepath.Base(cfg.Repo)+"-review-"+strconv.Itoa(pr.Number))
	dir := config.ChantiersDir()
	statePath, draftPath := state.PathFor(dir, key), state.ReviewPath(dir, key)
	m.busy = fmt.Sprintf(i18n.T("Lancement de la relecture de #%d…", "Starting the review of #%d…"), pr.Number)
	return m, func() tea.Msg {
		if _, err := os.Stat(path); err == nil {
			return doneMsg{err: fmt.Errorf(i18n.T("%s existe déjà", "%s already exists"), path)}
		}
		if out, err := exec.Command("git", "-C", cfg.Repo, "fetch", "--quiet", "origin",
			fmt.Sprintf("+refs/pull/%d/head:%s", pr.Number, remote)).CombinedOutput(); err != nil {
			return doneMsg{err: fmt.Errorf("git fetch #%d: %s", pr.Number, strings.TrimSpace(string(out)))}
		}
		// A branch left by an earlier review of the same PR: cairn's own.
		_ = exec.Command("git", "-C", cfg.Repo, "branch", "-D", branch).Run()
		_, pane, err := mux.CreateWorktree(cfg.Repo, branch, "origin/pr/"+strconv.Itoa(pr.Number), path, key)
		if err != nil {
			return doneMsg{err: err}
		}
		_ = os.Remove(draftPath)
		if err := state.NewReview(statePath, key, pr.Title, pr.URL).Save(); err != nil {
			return doneMsg{err: err}
		}
		name := mux.FreeName(lower, agents)
		if err := mux.StartAgent(name, cfg.AgentKind, pane, modelArgs(cfg.AgentKind, cfg.ModelPlan)...); err != nil {
			return doneMsg{err: fmt.Errorf(i18n.T("worktree prêt, mais l'agent n'a pas démarré : %w", "worktree ready, but the agent did not start: %w"), err), refresh: true}
		}
		err = mux.Prompt(name, chantier.ReviewPrompt(key, pr.Number, pr.URL, pr.Title, pr.Author, draftPath, statePath))
		_ = journal.Append(dir, key, fmt.Sprintf("relecture lancée : #%d (%s)", pr.Number, name))
		return doneMsg{text: fmt.Sprintf(i18n.T("%s : l'agent %s relit la PR #%d.", "%s: agent %s is reviewing PR #%d."), key, name, pr.Number), err: err, refresh: true}
	}
}

// isReviewWait: the agent wrote its draft review and waits for you.
func isReviewWait(w string) bool {
	w = strings.ToLower(w)
	return strings.Contains(w, "review") || strings.Contains(w, "relecture")
}

// reviewDraft is the agent's draft, read from <KEY>.review.md.
type reviewDraft struct {
	Verdict  string // approve, changes or comment
	Body     string
	Comments []reviewComment
}

type reviewComment struct {
	Path string
	Line int
	Body string
}

var (
	draftVerdictRe = regexp.MustCompile(`(?i)^\s*(?:verdict|décision)\s*:\s*(\S+)`)
	commentRe      = regexp.MustCompile("^\\s*[-*]\\s+`([^`:]+):(\\d+)(?:-\\d+)?`\\s*(?:[:—–-]\\s*)?(.*)$")
	commentHd      = regexp.MustCompile(`(?i)^#{1,6}\s+comment`)
)

func parseDraft(text string) reviewDraft {
	var d reviewDraft
	var body []string
	inComments := false
	for _, l := range strings.Split(text, "\n") {
		if d.Verdict == "" && len(body) == 0 && !inComments {
			if mm := draftVerdictRe.FindStringSubmatch(l); mm != nil {
				d.Verdict = strings.ToLower(strings.Trim(mm[1], "`*"))
				continue
			}
		}
		switch {
		case commentHd.MatchString(l):
			inComments = true
		case strings.HasPrefix(strings.TrimSpace(l), "#") && inComments:
			inComments = false
			body = append(body, l)
		case inComments:
			if mm := commentRe.FindStringSubmatch(l); mm != nil {
				n, _ := strconv.Atoi(mm[2])
				d.Comments = append(d.Comments, reviewComment{Path: strings.TrimPrefix(mm[1], "./"), Line: n, Body: strings.TrimSpace(mm[3])})
			} else if t := strings.TrimSpace(l); t != "" && len(d.Comments) > 0 {
				last := &d.Comments[len(d.Comments)-1]
				last.Body += "\n" + t
			}
		default:
			body = append(body, l)
		}
	}
	d.Body = strings.TrimSpace(strings.Join(body, "\n"))
	return d
}

func (d reviewDraft) event() string {
	switch d.Verdict {
	case "approve", "approuver", "approved", "ok":
		return "APPROVE"
	case "changes", "changements", "request_changes", "request-changes":
		return "REQUEST_CHANGES"
	}
	return "COMMENT"
}

func (d reviewDraft) verdictLabel() string {
	switch d.event() {
	case "APPROVE":
		return i18n.T("approuvée", "approve")
	case "REQUEST_CHANGES":
		return i18n.T("changements demandés", "request changes")
	}
	return i18n.T("commentaire", "comment")
}

var prURLRe = regexp.MustCompile(`github\.com/([^/]+)/([^/]+)/pull/(\d+)`)

// postReview posts the approved draft on the PR, as one GitHub review with
// its comments on the lines. GitHub refuses the whole review when one line
// is not in the diff: the comments then go in the body.
func (m Model) postReview(c *chantier.Chantier) (tea.Model, tea.Cmd) {
	s := c.State
	mm := prURLRe.FindStringSubmatch(s.Relecture)
	if mm == nil {
		m.say("", fmt.Errorf(i18n.T("lien de PR illisible : %s", "unreadable PR link: %s"), s.Relecture))
		return m, nil
	}
	dir := config.ChantiersDir()
	data, err := os.ReadFile(state.ReviewPath(dir, c.Key))
	if err != nil {
		m.say("", fmt.Errorf(i18n.T("pas de brouillon de relecture (%s) : demande-le à l'agent", "no draft review (%s): ask the agent for it"), state.ReviewPath(dir, c.Key)))
		return m, nil
	}
	d := parseDraft(string(data))
	if d.Body == "" && len(d.Comments) == 0 {
		m.say("", fmt.Errorf("%s", i18n.T("le brouillon de relecture est vide", "the draft review is empty")))
		return m, nil
	}
	key, wt, statePath := c.Key, c.Worktree, s.Path
	api := fmt.Sprintf("repos/%s/%s/pulls/%s/reviews", mm[1], mm[2], mm[3])
	m.busy = fmt.Sprintf(i18n.T("Envoi de la relecture de #%s…", "Posting the review of #%s…"), mm[3])
	return m, func() tea.Msg {
		commit := ""
		if wt != "" {
			if out, err := exec.Command("git", "-C", wt, "rev-parse", "HEAD").Output(); err == nil {
				commit = strings.TrimSpace(string(out))
			}
		}
		post := func(withComments bool) error {
			body := d.Body
			payload := map[string]any{"event": d.event()}
			if commit != "" {
				payload["commit_id"] = commit
			}
			if withComments && len(d.Comments) > 0 {
				var cs []map[string]any
				for _, c := range d.Comments {
					cs = append(cs, map[string]any{"path": c.Path, "line": c.Line, "side": "RIGHT", "body": c.Body})
				}
				payload["comments"] = cs
			} else if len(d.Comments) > 0 {
				var b strings.Builder
				b.WriteString(body + "\n\n")
				for _, c := range d.Comments {
					fmt.Fprintf(&b, "- `%s:%d` : %s\n", c.Path, c.Line, c.Body)
				}
				body = strings.TrimSpace(b.String())
			}
			if body == "" && d.event() != "APPROVE" {
				body = d.verdictLabel()
			}
			payload["body"] = body
			js, _ := json.Marshal(payload)
			cmd := exec.Command("gh", "api", "--method", "POST", api, "--input", "-")
			cmd.Stdin = bytes.NewReader(js)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("gh api %s: %s", api, strings.TrimSpace(string(out)))
			}
			return nil
		}
		note := ""
		err := post(true)
		if err != nil && len(d.Comments) > 0 {
			if post(false) == nil {
				err, note = nil, i18n.T(" (GitHub a refusé les commentaires sur les lignes : ils sont dans le texte de la review)", " (GitHub refused the line comments: they are in the review's text)")
			}
		}
		if err != nil {
			return doneMsg{err: err}
		}
		if st, lerr := state.Load(statePath); lerr == nil && st != nil {
			st.Set("attente", "")
			st.Set("phase", "livré")
			_ = st.Save()
		}
		_ = journal.Append(dir, key, "relecture postée : "+d.verdictLabel())
		return doneMsg{text: fmt.Sprintf(i18n.T("Relecture postée sur #%s : %s%s.", "Review posted on #%s: %s%s."), mm[3], d.verdictLabel(), note), refresh: true}
	}
}

// draftOf reads the draft review of a review chantier, "" when none yet.
func draftOf(c *chantier.Chantier) string {
	if c == nil || c.State == nil || c.State.Relecture == "" {
		return ""
	}
	data, _ := os.ReadFile(state.ReviewPath(config.ChantiersDir(), c.Key))
	return strings.TrimSpace(string(data))
}

func reviewTitle() string { return i18n.T("Relecture", "Review") }

// secReview shows the draft review: verdict, summary, comments.
func (m Model) secReview(b *detailBuilder, c *chantier.Chantier) {
	if c.State == nil || c.State.Relecture == "" {
		return
	}
	text := draftOf(c)
	if text == "" {
		b.section(reviewTitle(), "", c.State.Relecture)
		b.add(hang("  ", sMuted.Render(i18n.T("L'agent n'a pas encore écrit son brouillon.", "The agent has not written its draft yet.")), b.w)...)
		return
	}
	d := parseDraft(text)
	b.section(reviewTitle(), fmt.Sprintf("%s · %d", d.verdictLabel(), len(d.Comments)), state.ReviewPath(config.ChantiersDir(), c.Key))
	for _, l := range strings.Split(d.Body, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			b.add(hang("  ", sSoft.Render(plainMD(t)), b.w)...)
		}
	}
	for _, cm := range d.Comments {
		b.add(hang("  "+sMuted.Render("▸ "), sBold.Render(fmt.Sprintf("%s:%d", cm.Path, cm.Line))+"  "+plainMD(strings.ReplaceAll(cm.Body, "\n", " ")), b.w)...)
	}
}

func chantiersDir() string { return config.ChantiersDir() }

const reviewDraftMax = 60_000

func reviewDraftKey(key string) string { return answerKey(key, "review-tests") }

type reviewTestsMsg struct {
	key  string
	done doneMsg
}

func (m Model) reviewDir(c *chantier.Chantier) string {
	if c.Worktree != "" {
		return c.Worktree
	}
	if p := m.projectOf(c); p != nil {
		return p.cfg.Repo
	}
	return ""
}

func (m Model) reviewTestsButton(c *chantier.Chantier) button {
	label := i18n.T("Lister les tests", "List the tests")
	if c.State != nil && len(c.State.ManualSteps) > 0 {
		label = i18n.T("Refaire les tests", "Redo the tests")
	}
	_, drafting := m.answered[reviewDraftKey(c.Key)]
	return button{"m", label, c.ForReview && c.OpenPR() != nil && m.reviewDir(c) != "" && !drafting}
}

func reviewTestsPrompt(key, title, prURL, prBody, diff string) string {
	return fmt.Sprintf(i18n.T(
		"Tu aides un humain à relire la pull request %s (%s), qu'il n'a pas écrite : %s\n\n"+
			"Écris la liste des tests qu'il doit faire à la main pour vérifier ce changement. Lis le code autour du diff "+
			"pour trouver les noms exacts (page, bouton, commande, champ, valeur attendue) et la façon de lancer le projet.\n\n"+
			"Réponds UNIQUEMENT avec le contenu de la section, sans titre ni bloc de code ni phrase autour :\n"+
			"- d'abord, en lignes simples (sans case), ce qu'il faut pour commencer : la commande à lancer, la page à ouvrir, le compte ou la donnée à avoir ;\n"+
			"- puis une case `- [ ]` par étape : une action, une flèche `→`, ce qu'on doit voir. "+
			"« Clique sur Exporter → un fichier `freelances.csv` se télécharge, avec une colonne Modèle. » Pas « vérifier que l'export fonctionne » ;\n"+
			"- le cas normal d'abord, puis les cas limites qui comptent (vide, erreur, droits) et ce qui ne doit pas changer, "+
			"en particulier ce que le diff peut casser ailleurs ;\n"+
			"- 3 à 10 étapes, en mots simples et précis.\n"+
			"Si le changement ne peut pas s'essayer à la main, réponds une seule ligne qui dit pourquoi et ce qui le couvre (tests, CI).\n\n"+
			"Description de la PR :\n%s\n\nDiff :\n%s",
		"You help a human review pull request %s (%s), which they did not write: %s\n\n"+
			"Write the list of tests they must do by hand to check this change. Read the code around the diff "+
			"to find the exact names (page, button, command, field, expected value) and how to run the project.\n\n"+
			"Answer ONLY with the section's content, no heading, no code fence, no sentence around it:\n"+
			"- first, as plain lines (no box), what is needed to start: the command to run, the page to open, the account or data to have;\n"+
			"- then one `- [ ]` box per step: one action, an arrow `→`, what one must see. "+
			"\"Click Export → a `freelances.csv` file downloads, with a Model column.\" Not \"check that export works\";\n"+
			"- the normal case first, then the edge cases that matter (empty, error, permissions) and what must not change, "+
			"especially what the diff may break elsewhere;\n"+
			"- 3 to 10 steps, in plain, precise words.\n"+
			"If the change cannot be tried by hand, answer one line saying why and what covers it (tests, CI).\n\n"+
			"PR description:\n%s\n\nDiff:\n%s"), key, title, prURL, prBody, diff)
}

func cleanSection(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, s[:strings.IndexByte(s+"\n", '\n')])
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "#") {
		lines = lines[1:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

var prForReview = func(dir, url string) (body, diff string, err error) {
	view := exec.Command("gh", "pr", "view", url, "--json", "body", "-q", ".body")
	view.Dir = dir
	out, err := view.Output()
	if err != nil {
		return "", "", fmt.Errorf(i18n.T("gh pr view a échoué : %w", "gh pr view failed: %w"), err)
	}
	body = strings.TrimSpace(string(out))
	d := exec.Command("gh", "pr", "diff", url)
	d.Dir = dir
	out, err = d.Output()
	if err != nil {
		return "", "", fmt.Errorf(i18n.T("gh pr diff a échoué : %w", "gh pr diff failed: %w"), err)
	}
	diff = string(out)
	if len(diff) > reviewDraftMax {
		diff = diff[:reviewDraftMax] + "\n" + i18n.T("[… diff coupé : lis le reste dans le code]", "[… diff cut: read the rest in the code]")
	}
	if body == "" {
		body = i18n.T("(vide)", "(empty)")
	}
	return body, diff, nil
}

func (m Model) listReviewTests() (tea.Model, tea.Cmd) {
	c := m.selected()
	if c == nil || !m.reviewTestsButton(c).enabled {
		return m, nil
	}
	key, title, url, dir := c.Key, c.Title(), c.OpenPR().URL, m.reviewDir(c)
	path := planPath(c)
	m.answered[reviewDraftKey(key)] = ""
	m.say(fmt.Sprintf(i18n.T("Un agent à part (%s) lit la PR et écrit les tests à faire : ils s'affichent ici dans une à deux minutes.",
		"An agent of its own (%s) reads the PR and writes the tests to do: they show here in a minute or two."), askModel), nil)
	return m, func() tea.Msg {
		fail := func(err error) tea.Msg {
			return reviewTestsMsg{key, doneMsg{err: fmt.Errorf(i18n.T("tests à la main de %s : %w", "manual tests of %s: %w"), key, err)}}
		}
		body, diff, err := prForReview(dir, url)
		if err != nil {
			return fail(err)
		}
		answer, err := ask(dir, reviewTestsPrompt(key, title, url, body, diff))
		if err != nil {
			return fail(err)
		}
		section := cleanSection(answer)
		if section == "" {
			return fail(fmt.Errorf("%s", i18n.T("réponse vide", "empty answer")))
		}
		s, err := state.Load(path)
		if err != nil {
			return fail(err)
		}
		if s == nil {
			if err := os.MkdirAll(config.ChantiersDir(), 0o755); err != nil {
				return fail(err)
			}
			s = state.NewReview(path, key, title)
		}
		s.SetManual(section)
		if err := s.Save(); err != nil {
			return fail(err)
		}
		_ = journal.Append(config.ChantiersDir(), key, "tests à la main listés pour la relecture")
		text := fmt.Sprintf(i18n.T("%s : %d tests à faire à la main, à cocher au fur et à mesure.", "%s: %d tests to do by hand, to tick as you go."), key, len(s.ManualSteps))
		if len(s.ManualSteps) == 0 {
			text = fmt.Sprintf(i18n.T("%s : rien à tester à la main, l'agent dit pourquoi dans la section.", "%s: nothing to test by hand, the agent says why in the section."), key)
		}
		return reviewTestsMsg{key, doneMsg{text: text, refresh: true}}
	}
}

// noteReviewSteps writes, in a review's own plan, what the reviewer found
// under each step: they keep it for the review, there is no agent to tell.
func (m Model) noteReviewSteps(c *chantier.Chantier, rs []manualReport, ids []string) (tea.Model, tea.Cmd) {
	s, err := state.Load(c.State.Path)
	if err != nil || s == nil {
		m.say("", err)
		return m, nil
	}
	var nums []string
	for _, r := range rs {
		mark, note := "✎", r.note
		if r.ko {
			mark = "✗"
			if note == "" {
				note = i18n.T("ne marche pas", "does not work")
			}
		}
		if s.NoteManualAs(r.n-1, mark, note) {
			nums = append(nums, fmt.Sprint(r.n))
		}
	}
	if len(nums) == 0 {
		return m, nil
	}
	if err := s.Save(); err != nil {
		m.say("", err)
		return m, nil
	}
	c.State = s
	st := m.drafts()
	for _, id := range ids {
		st.set(id, manualDraft{})
	}
	list := strings.Join(nums, ", ")
	_ = journal.Append(config.ChantiersDir(), c.Key, fmt.Sprintf("relecture : notes sur l'étape %s", list))
	m.say(fmt.Sprintf(i18n.T("Étape %s : noté sous l'étape, pour ta relecture (c pour commenter la PR).",
		"Step %s: noted under the step, for your review (c to comment on the PR)."), list), nil)
	return m, nil
}
