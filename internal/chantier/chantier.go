// Package chantier joins tickets, git worktrees, pull requests, herdr agents
// and chantier files into one list of "where is each piece of work".
package chantier

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"cairn/internal/i18n"
	"cairn/internal/mux"
	"cairn/internal/state"
	"cairn/internal/tracker"
)

type Phase int

const (
	ToPlan Phase = iota
	Plan
	Build
	Review
	Shipped
)

var phaseNames = map[Phase]string{ToPlan: "À planifier", Plan: "Plan", Build: "Build", Review: "Review", Shipped: "Livré"}

// String is the stable (French) name, written to the journal: never translate it.
func (p Phase) String() string { return phaseNames[p] }

// Label is the name shown on screen, in the interface language.
func (p Phase) Label() string {
	switch p {
	case ToPlan:
		return i18n.T("À planifier", "To plan")
	case Shipped:
		return i18n.T("Livré", "Shipped")
	}
	return phaseNames[p]
}

// Flow is the phase line shown in the detail view.
var Flow = []Phase{Plan, Build, Review, Shipped}

type Chantier struct {
	Key        string
	Project    string // name of the project it belongs to
	Issue      *tracker.Issue
	PRs        []tracker.PullRequest // oldest first
	Worktree   string                // empty when no worktree yet
	Main       bool                  // worktree is the repo's main checkout
	Branch     string
	Workspaces []string
	State      *state.State
	Agents     []mux.Agent
	Phase      Phase
	// ForReview is someone else's work you review: it has pull requests,
	// none of them is yours and the ticket is not assigned to you. You do not
	// ship it.
	ForReview bool
	// Manual is a phase set by hand (statut: in the chantier file).
	Manual bool
}

// PhaseLabel is the phase shown on screen; a review says so.
func (c *Chantier) PhaseLabel() string {
	if c.ForReview && c.Phase != Shipped && !c.Manual {
		return i18n.T("Relecture", "Reviewing")
	}
	if c.Manual {
		return c.Phase.Label() + " ✎"
	}
	return c.Phase.Label()
}

func (c *Chantier) Title() string {
	if c.Issue != nil && c.Issue.Title != "" {
		return c.Issue.Title
	}
	if c.State != nil && c.State.Title != "" {
		return c.State.Title
	}
	return c.Branch
}

// Waiting is why the chantier needs you now, or "".
func (c *Chantier) Waiting() string {
	if c.State != nil && c.State.Waiting != "" {
		return c.State.Waiting
	}
	for _, a := range c.Agents {
		if a.Status == "blocked" {
			return a.Label() + i18n.T(" attend une réponse", " is waiting for an answer")
		}
	}
	return ""
}

// OpenPR returns the first non-closed pull request.
func (c *Chantier) OpenPR() *tracker.PullRequest {
	for i, pr := range c.PRs {
		if pr.State == "open" || pr.State == "draft" {
			return &c.PRs[i]
		}
	}
	return nil
}

// LastPR is the open pull request, else the latest one, else nil.
func (c *Chantier) LastPR() *tracker.PullRequest {
	if pr := c.OpenPR(); pr != nil {
		return pr
	}
	if len(c.PRs) == 0 {
		return nil
	}
	return &c.PRs[len(c.PRs)-1]
}

// Token is the short status shown in herdr's sidebar.
func (c *Chantier) Token() string {
	if w := c.Waiting(); w != "" {
		return "⚠ " + w
	}
	s := c.Key + " · " + c.PhaseLabel()
	if c.State != nil && len(c.State.Tasks) > 0 {
		s += fmt.Sprintf(" %d/%d", c.State.DoneCount(), len(c.State.Tasks))
	}
	return s
}

// ParsePhase reads a phase as written in a chantier file (plan, build,
// review, livré…).
func ParsePhase(s string) (Phase, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "à planifier", "a planifier", "todo", "to plan":
		return ToPlan, true
	case "plan":
		return Plan, true
	case "build", "en cours":
		return Build, true
	case "review":
		return Review, true
	case "livré", "livre", "shipped", "done":
		return Shipped, true
	}
	return 0, false
}

// Statut is how a phase is written in the statut: field.
func (p Phase) Statut() string {
	return map[Phase]string{ToPlan: "todo", Plan: "plan", Build: "build", Review: "review", Shipped: "livré"}[p]
}

func derivePhase(c *Chantier) Phase {
	if c.State != nil {
		if p, ok := ParsePhase(c.State.Statut); ok {
			c.Manual = true
			return p
		}
	}
	if len(c.PRs) > 0 {
		// Shipped once a pull request is merged and none is left open: a
		// pull request closed without merging ships nothing, the work goes on.
		open, merged := false, false
		for _, pr := range c.PRs {
			switch pr.State {
			case "merged":
				merged = true
			case "closed":
			default:
				open = true
			}
		}
		if (merged && !open) || (c.Issue != nil && c.Issue.Done) {
			return Shipped
		}
	}
	if c.State != nil {
		if p, ok := ParsePhase(c.State.Phase); ok && p != ToPlan {
			// In review means a pull request is open: once every one is
			// closed without merging, the ticket is back in progress.
			if p == Review && len(c.PRs) > 0 && c.OpenPR() == nil {
				return Build
			}
			return p
		}
	}
	if c.OpenPR() != nil {
		return Review
	}
	if c.Worktree != "" {
		return Build
	}
	return ToPlan
}

// withGitHub corrects PR states from GitHub, which wins over a tracker's
// copy that can lag behind.
func withGitHub(prs []tracker.PullRequest, gh map[string]string) []tracker.PullRequest {
	prs = append([]tracker.PullRequest(nil), prs...)
	for i, pr := range prs {
		switch gh[pr.URL] {
		case "MERGED":
			prs[i].State = "merged"
		case "CLOSED":
			prs[i].State = "closed"
		}
	}
	return prs
}

// KeyRe finds a ticket key of one of the prefixes (YAK, EIDO…) in a branch name.
func KeyRe(prefixes ...string) *regexp.Regexp {
	alt := make([]string, len(prefixes))
	for i, p := range prefixes {
		alt[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile(`(?i)(?:^|[/_-])((?:` + strings.Join(alt, "|") + `)-(?:PR)?\d+)(?:$|[^0-9])`)
}

// ReviewKey is the key of a chantier that reviews a pull request: its
// ticket's when the branch or the title names one, else PREFIX-PR<number>.
func ReviewKey(prefix string, number int, branch, title string) string {
	re := KeyRe(prefix)
	for _, s := range []string{branch, title} {
		if m := re.FindStringSubmatch(s); m != nil && !IsReviewKey(m[1]) {
			return strings.ToUpper(m[1])
		}
	}
	return fmt.Sprintf("%s-PR%d", strings.ToUpper(prefix), number)
}

// IsReviewKey reports a key made for a pull request with no ticket.
func IsReviewKey(key string) bool {
	_, num, _ := strings.Cut(strings.ToUpper(key), "-")
	return strings.HasPrefix(num, "PR")
}

// Source is what one project knows.
type Source struct {
	Project string // project name
	Key     string // ticket prefix
	Repo    string // main checkout
	// Issues are the tickets to show, may be nil when the tracker is unreachable.
	Issues    []tracker.Issue
	Worktrees []mux.Worktree
	// BranchPRs are your pull requests on GitHub, by branch, newest first.
	// nil when GitHub could not be read.
	BranchPRs map[string][]tracker.PullRequest
}

type Input struct {
	ChantiersDir string
	Sources      []Source
	Snapshot     mux.Snapshot
	// GitHubPRs is the state GitHub reports for a PR URL (OPEN, MERGED,
	// CLOSED). It wins over the tracker's copy, which can lag behind.
	GitHubPRs map[string]string
}

// Gather returns the chantiers, most urgent first, and the agents that belong to none.
func Gather(in Input) ([]*Chantier, []mux.Agent) {
	byKey := map[string]*Chantier{}
	get := func(key, project string) *Chantier {
		key = strings.ToUpper(key)
		c, ok := byKey[key]
		if !ok {
			c = &Chantier{Key: key, Project: project}
			byKey[key] = c
		}
		return c
	}
	for _, src := range in.Sources {
		for i := range src.Issues {
			if c := get(src.Issues[i].ID, src.Project); c.Issue == nil {
				is := src.Issues[i]
				c.Issue = &is
			}
		}
		re := KeyRe(src.Key)
		repo := filepath.Clean(src.Repo)
		for _, wt := range src.Worktrees {
			m := re.FindStringSubmatch(wt.Branch)
			if m == nil {
				continue
			}
			c := get(m[1], src.Project)
			if c.Worktree != "" && filepath.Clean(wt.Path) == repo {
				continue // a linked worktree wins over the main checkout
			}
			c.Worktree, c.Branch = wt.Path, wt.Branch
			c.Main = filepath.Clean(wt.Path) == repo
			c.Workspaces = nil
			if wt.OpenWorkspaceID != "" && !c.Main {
				c.Workspaces = append(c.Workspaces, wt.OpenWorkspaceID)
			}
		}
		mine := map[string]bool{}
		for _, prs := range src.BranchPRs {
			for _, pr := range prs {
				mine[pr.URL] = true
			}
		}
		for _, c := range byKey {
			if c.Project != src.Project {
				continue
			}
			var prs []tracker.PullRequest
			if c.Issue != nil {
				prs = append(prs, c.Issue.PullRequests...)
			}
			// GitHub lists newest first; chantiers keep the oldest first.
			found := src.BranchPRs[c.Branch]
			for i := len(found) - 1; i >= 0; i-- {
				if c.Branch != "" && !hasPR(prs, found[i].URL) {
					prs = append(prs, found[i])
				}
			}
			c.PRs = withGitHub(prs, in.GitHubPRs)
			// A ticket assigned to you is yours to carry on, whoever opened
			// its pull request (a bot often does).
			c.ForReview = src.BranchPRs != nil && len(c.PRs) > 0 && !anyPR(c.PRs, mine) && (c.Issue == nil || !c.Issue.Mine)
		}
	}
	for key, c := range byKey {
		if s, err := state.Load(state.PathFor(in.ChantiersDir, key)); err == nil {
			c.State = s
		}
		// A review started from cairn: someone else's PR, whatever the
		// tracker knows of it.
		if c.State != nil && c.State.Relecture != "" {
			c.ForReview = true
			if !hasPR(c.PRs, c.State.Relecture) {
				c.PRs = withGitHub(append(c.PRs, tracker.PullRequest{URL: c.State.Relecture, Number: prNumber(c.State.Relecture), State: "open", Branch: c.Branch}), in.GitHubPRs)
			}
		}
	}

	var others []mux.Agent
	for _, a := range in.Snapshot.Agents {
		if c := owner(a, byKey); c != nil {
			c.Agents = append(c.Agents, a)
			if !contains(c.Workspaces, a.WorkspaceID) {
				c.Workspaces = append(c.Workspaces, a.WorkspaceID)
			}
		} else {
			others = append(others, a)
		}
	}

	list := make([]*Chantier, 0, len(byKey))
	for _, c := range byKey {
		c.Phase = derivePhase(c)
		list = append(list, c)
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if (a.Waiting() != "") != (b.Waiting() != "") {
			return a.Waiting() != ""
		}
		if rank(a.Phase) != rank(b.Phase) {
			return rank(a.Phase) < rank(b.Phase)
		}
		return a.Key < b.Key
	})
	return list, others
}

func rank(p Phase) int {
	return map[Phase]int{Review: 0, Build: 1, Plan: 2, ToPlan: 3, Shipped: 4}[p]
}

// owner picks the chantier an agent works on: by worktree, or — in the shared
// main checkout — only when its name or title names the ticket.
func owner(a mux.Agent, byKey map[string]*Chantier) *Chantier {
	dir := filepath.Clean(a.Dir())
	var best *Chantier
	for _, c := range byKey {
		if c.Worktree == "" || c.Main {
			continue
		}
		wt := filepath.Clean(c.Worktree)
		if dir == wt || strings.HasPrefix(dir, wt+string(filepath.Separator)) {
			if best == nil || len(wt) > len(best.Worktree) {
				best = c
			}
		}
	}
	if best != nil {
		return best
	}
	text := strings.ToUpper(a.Name + " " + a.Title)
	for key, c := range byKey {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(key) + `\b`).MatchString(text) {
			return c
		}
	}
	return nil
}

// anyPR reports whether one of prs is in urls.
func anyPR(prs []tracker.PullRequest, urls map[string]bool) bool {
	for _, p := range prs {
		if urls[p.URL] {
			return true
		}
	}
	return false
}

func hasPR(prs []tracker.PullRequest, url string) bool {
	for _, p := range prs {
		if p.URL == url {
			return true
		}
	}
	return false
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// Slug turns a title into a branch-safe slug of at most max bytes.
func Slug(title string, max int) string {
	var b strings.Builder
	dash := false
	for _, r := range norm.NFD.String(strings.ToLower(title)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > max {
		s = strings.TrimRight(s[:max], "-")
	}
	return s
}

// prNumber is the number at the end of a pull request URL, 0 if none.
func prNumber(url string) int {
	n, _ := strconv.Atoi(url[strings.LastIndex(url, "/")+1:])
	return n
}

// ReviewPrompt is what the agent of a review chantier is asked first: read
// the PR, write a draft review in draftPath, and stop for the human. cairn
// posts it on GitHub once approved.
func ReviewPrompt(key string, number int, url, title, author, draftPath, statePath string) string {
	return fmt.Sprintf(i18n.T("Relis la PR #%d « %s » de %s (%s) pour le chantier %s. Le worktree est sur son dernier commit. "+
		"Lis la description et le ticket lié s'il y en a un (`gh pr view %d`), puis le diff (`gh pr diff %d`, ou git diff contre la base). "+
		"Cherche d'abord ce qui casse : bugs, cas limites, sécurité et données, migrations, effets de bord ailleurs dans le dépôt, tests manquants ; "+
		"puis la lisibilité seulement si ça compte. Confie les recherches dans le dépôt au sous-agent cairn-explorer et les tests ou le build "+
		"au sous-agent cairn-runner. Ne modifie aucun fichier du dépôt, ne commite rien, ne poste rien sur GitHub. "+
		"Écris ta relecture dans %s, exactement sous cette forme :\n"+
		"verdict: approve | changes | comment\n\n"+
		"<le résumé pour l'auteur, en markdown : ce que fait la PR, ce qui va, ce qui bloque>\n\n"+
		"## Commentaires\n"+
		"- `chemin/du/fichier.ts:42` : le commentaire, avec la correction proposée\n\n"+
		"Un commentaire par problème, sur une ligne ajoutée ou modifiée par la PR (le numéro de ligne du nouveau fichier). Écris pour l'auteur, "+
		"dans sa langue, sans formule creuse. Quand c'est écrit, mets `attente: Valider la review` dans %s et arrête-toi : "+
		"je relis ton brouillon, je le corrige si besoin, et cairn le poste sur la PR.",
		"Review PR #%d \"%s\" by %s (%s) for chantier %s. The worktree is on its latest commit. "+
			"Read the description and the linked ticket if any (`gh pr view %d`), then the diff (`gh pr diff %d`, or git diff against the base). "+
			"Look first for what breaks: bugs, edge cases, security and data, migrations, side effects elsewhere in the repository, missing tests; "+
			"then readability only where it matters. Hand searches in the repository to the cairn-explorer subagent and tests or the build "+
			"to the cairn-runner subagent. Do not change any file of the repository, commit nothing, post nothing on GitHub. "+
			"Write your review in %s, exactly in this shape:\n"+
			"verdict: approve | changes | comment\n\n"+
			"<the summary for the author, in markdown: what the PR does, what is good, what blocks>\n\n"+
			"## Commentaires\n"+
			"- `path/to/file.ts:42`: the comment, with the suggested fix\n\n"+
			"One comment per problem, on a line the PR adds or changes (the line number in the new file). Write for the author, "+
			"in their language, without empty phrases. Once written, set `attente: Valider la review` in %s and stop: "+
			"I read your draft, fix it if needed, and cairn posts it on the PR."),
		number, title, author, url, key, number, number, draftPath, statePath)
}

// PlanPrompt is what a new chantier's agent is asked first.
// guide says where the agent reads the ticket (see tracker.Tracker.Guide).
func PlanPrompt(key, title, statePath, guide string) string {
	return fmt.Sprintf(i18n.T("Planifie le ticket %s « %s » avec le workflow cairn (skill cairn). "+
		"%s, puis construis le plan en suivant la section « Construire le plan » du skill, étape par étape, et écris-le dans %s. "+
		"Le plan doit suffire à un agent neuf pour construire le ticket sans refaire l'exploration. Confie les recherches dans le dépôt "+
		"au sous-agent cairn-explorer (plusieurs en parallèle si les questions sont indépendantes) plutôt que de le lire toi-même. "+
		"Termine par `attente: Valider le plan` et arrête-toi : ne code rien avant ma validation.",
		"Plan ticket %s \"%s\" with the cairn workflow (cairn skill). "+
			"%s, then build the plan by following the \"Construire le plan\" section of the skill, step by step, and write it in %s. "+
			"The plan must let a new agent build the ticket without exploring again. Hand searches in the repository "+
			"to the cairn-explorer subagent (several in parallel when the questions are independent) rather than reading it yourself. "+
			"Finish with `attente: Valider le plan` and stop: write no code before I approve."),
		key, title, guide, statePath)
}

// BuildPrompt is sent when the plan is approved.
func BuildPrompt(statePath string) string {
	return fmt.Sprintf(i18n.T("Plan validé. Passe %s en `phase: build` et implémente-le : passe chaque tâche en [~] quand tu la "+
		"commences et en [x] quand elle est finie, et note les preuves de test sous « ## Preuves ». Fais tourner les tests, le build et "+
		"le lint par le sous-agent cairn-runner, et les recherches dans le dépôt par cairn-explorer : ton contexte reste petit. Tiens aussi la section "+
		"« ## Comment ça marche » (voir le skill cairn) : comment c'est construit, où, quand ça s'exécute et où vivent les données, "+
		"pour que je puisse répondre aux questions sur le ticket sans lire le code. Quand le changement peut s'essayer à la main, "+
		"écris aussi « ## Tester à la main » : ce qu'il faut lancer, puis des étapes courtes « fais ça → vérifie ça ». Ne pousse rien et n'ouvre "+
		"pas de PR toi-même : quand tout est prêt, mets `attente: Prêt à pousser` avec en une ligne ce qui partira, et "+
		"arrête-toi. L'humain relit et autorise le push dans cairn (ou te le demande dans le chat) ; la PR s'autorise à part.",
		"Plan approved. Set %s to `phase: build` and implement it: mark each task [~] when you "+
			"start it and [x] when it is done, and write the test proofs under \"## Preuves\". Run the tests, the build and "+
			"the lint through the cairn-runner subagent, and searches in the repository through cairn-explorer: your context stays small. Also keep the "+
			"\"## Comment ça marche\" section (see the cairn skill): how it is built, where, when it runs and where the data lives, "+
			"so I can answer questions on the ticket without reading the code. When the change can be tried by hand, "+
			"also write \"## Tester à la main\": what to start, then short steps \"do this → check that\". Do not push and do not open "+
			"a PR yourself: when everything is ready, set `attente: Prêt à pousser` followed by one line on what will ship, and "+
			"stop. The human reviews and allows the push in cairn (or asks you in the chat); the PR is allowed separately."), statePath)
}

// ApprovedPrompt is sent when the human approves what the agent waits for
// outside the plan phase: a new plan for changes on an open PR, a question…
// The agent picks up where it stopped, in the phase it is in.
func ApprovedPrompt(statePath, waiting string) string {
	return fmt.Sprintf(i18n.T("Validé : « %s ». J'ai vidé `attente:` dans %s. Reprends là où tu t'es arrêté et fais ce qui était validé, "+
		"en tenant le plan à jour (tâches [~]/[x], preuves, « Comment ça marche ») ; tests, build et lint par cairn-runner, recherches "+
		"par cairn-explorer. S'il te faut une autre validation, remets `attente:` et arrête-toi.",
		"Approved: \"%s\". I cleared `attente:` in %s. Pick up where you stopped and do what was approved, "+
			"keeping the plan up to date (tasks [~]/[x], proofs, \"Comment ça marche\"); tests, build and lint through cairn-runner, "+
			"searches through cairn-explorer. If you need another approval, set `attente:` again and stop."), waiting, statePath)
}

// FreshBuildPrompt starts the build with a new agent: the one that planned
// stopped, everything it established is in the plan.
func FreshBuildPrompt(key, statePath string) string {
	return fmt.Sprintf(i18n.T("Tu prends la suite de l'agent qui a planifié le ticket %s (workflow cairn, skill cairn). "+
		"Tout ce qu'il a établi est dans %s : lis-le d'abord, en entier. Ne refais pas l'exploration ; pour vérifier un point "+
		"précis, demande au sous-agent cairn-explorer.\n\n",
		"You take over from the agent that planned ticket %s (cairn workflow, cairn skill). "+
			"Everything it established is in %s: read it first, all of it. Do not explore again; to check a specific point, "+
			"ask the cairn-explorer subagent.\n\n"), key, statePath) + BuildPrompt(statePath)
}

// HandoffPrompt asks the agent at work to write what the next one needs.
func HandoffPrompt(statePath string) string {
	return fmt.Sprintf(i18n.T("Un agent neuf va reprendre ce chantier pour alléger le contexte. Termine l'étape en cours si elle "+
		"prend moins d'une minute, sinon arrête-toi là. Mets le plan %s à jour (tâches, preuves, « Comment ça marche »), puis écris "+
		"une section « ## Reprise » de 5 à 15 lignes pour lui : où tu en es exactement, ce qui reste en cours, ce que tu as essayé "+
		"qui n'a pas marché et pourquoi, les pièges du code, la prochaine étape. Pas ce qui est déjà dans le plan ou dans git. "+
		"Lance `cairn sync` et arrête-toi : ne commence rien d'autre.",
		"A new agent will take over this ticket to lighten the context. Finish the current step if it takes under a minute, "+
			"otherwise stop there. Update the plan %s (tasks, proofs, \"Comment ça marche\"), then write a \"## Reprise\" section of "+
			"5 to 15 lines for it: exactly where you are, what is in progress, what you tried that did not work and why, the "+
			"traps in the code, the next step. Not what is already in the plan or in git. Run `cairn sync` and stop: start nothing else."), statePath)
}

// ResumePrompt starts the agent that takes over from a handoff.
func ResumePrompt(key, statePath, base string) string {
	return fmt.Sprintf(i18n.T("Tu reprends le ticket %s (workflow cairn, skill cairn) à la suite d'un autre agent. Lis le plan %s "+
		"en entier, sa section « ## Reprise » d'abord, puis regarde ce qui est déjà fait : `git log --oneline %[3]s..HEAD` et "+
		"`git diff --stat %[3]s...HEAD`, et `git status` pour ce qui n'est pas commité. Ne refais pas l'exploration ; pour vérifier "+
		"un point, demande au sous-agent cairn-explorer. Puis continue le travail là où il s'est arrêté, avec les règles du skill "+
		"(tâches, preuves, tests par cairn-runner, pas de push sans feu vert). La section « ## Reprise » reste : la prochaine "+
		"passation la réécrira.",
		"You take over ticket %s (cairn workflow, cairn skill) from another agent. Read the plan %s in full, its \"## Reprise\" "+
			"section first, then look at what is done: `git log --oneline %[3]s..HEAD` and `git diff --stat %[3]s...HEAD`, and "+
			"`git status` for what is not committed. Do not explore again; to check a point, ask the cairn-explorer subagent. Then "+
			"carry on where it stopped, with the skill's rules (tasks, proofs, tests through cairn-runner, no push without a go-ahead). "+
			"The \"## Reprise\" section stays: the next handoff will rewrite it."), key, statePath, base)
}

// AskPrompt is a question on the implementation, for a short-lived agent
// that reads the code and answers on its standard output.
func AskPrompt(key, statePath, question string) string {
	return fmt.Sprintf(i18n.T("Question de l'humain sur l'implémentation du ticket %s, dans ce dépôt :\n« %s »\n\n"+
		"Le plan du ticket, avec sa section « Comment ça marche », est dans %s : lis-le d'abord. Vérifie la réponse dans le "+
		"code (lis seulement ce qu'il faut), puis réponds en 2 à 8 lignes de markdown, en citant les endroits en `fichier:ligne`. "+
		"Des faits vérifiés, pas des suppositions ; si tu ne trouves pas, dis-le et dis où tu as cherché. Ta réponse est "+
		"recopiée telle quelle dans le plan : pas de préambule ni de formule de politesse, rien d'autre que la réponse.",
		"The human's question on how ticket %s is implemented, in this repository:\n\"%s\"\n\n"+
			"The ticket's plan, with its \"Comment ça marche\" section, is in %s: read it first. Check the answer in the code "+
			"(read only what you need), then answer in 2 to 8 lines of markdown, citing places as `file:line`. Facts you "+
			"checked, not guesses; if you do not find it, say so and say where you looked. Your answer is copied as is into "+
			"the plan: no preamble and no pleasantries, nothing but the answer."), key, question, statePath)
}
