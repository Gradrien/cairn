package tui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"cairn/internal/chantier"
	"cairn/internal/config"
	"cairn/internal/i18n"
	"cairn/internal/journal"
	"cairn/internal/state"
)

// The manual test of a review: someone else's pull request comes with no
// plan of yours, so nothing tells you what to try by hand. On demand, a
// short-lived agent reads the PR (description and diff) and the code, and
// writes the steps under "## Tester à la main" of a plan file kept for the
// review. You tick them in cairn like any other; a step that fails keeps
// what you saw under it, for your review comments.

// reviewDraftMax caps the diff handed to the agent: past it, the agent reads
// the rest in the code.
const reviewDraftMax = 60_000

// reviewDraftKey marks, in m.answered, a list being written for a review.
func reviewDraftKey(key string) string { return answerKey(key, "review-tests") }

// reviewTestsMsg ends a draft: the flag drops, then it reads as a doneMsg.
type reviewTestsMsg struct {
	key  string
	done doneMsg
}

// reviewDir is where the agent reads the code: the chantier's worktree, or
// the project's checkout.
func (m Model) reviewDir(c *chantier.Chantier) string {
	if c.Worktree != "" {
		return c.Worktree
	}
	if p := m.projectOf(c); p != nil {
		return p.cfg.Repo
	}
	return ""
}

// reviewTestsButton is m on a review: list the tests to do by hand, or
// list them again.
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

// cleanSection drops what an agent may wrap the section in: a code fence,
// the section's own heading.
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

// prForReview reads what the agent needs from GitHub: the description and
// the diff, cut to reviewDraftMax.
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

// listReviewTests has a short-lived agent write the review's manual test.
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

// noteReviewStep keeps what the reviewer saw under a step that failed:
// there is no agent of theirs to fix it, the note feeds the review.
func (m Model) noteReviewStep(c *chantier.Chantier, n int, seen string) (tea.Model, tea.Cmd) {
	s, err := state.Load(c.State.Path)
	if err != nil || s == nil {
		m.say("", err)
		return m, nil
	}
	if !s.NoteManual(n, seen) {
		return m, nil
	}
	if err := s.Save(); err != nil {
		m.say("", err)
		return m, nil
	}
	c.State = s
	_ = journal.Append(config.ChantiersDir(), c.Key, fmt.Sprintf("relecture : étape %d ne marche pas", n+1))
	m.say(fmt.Sprintf(i18n.T("Étape %d : noté sous l'étape, pour ta relecture (c pour commenter la PR).",
		"Step %d: noted under the step, for your review (c to comment on the PR)."), n+1), nil)
	return m, nil
}
