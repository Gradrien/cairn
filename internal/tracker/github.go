package tracker

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// BranchPRs lists your pull requests of the repository's GitHub remote by
// head branch, newest first: they tie a chantier to its PR whatever the
// tracker knows. Nil when the repository is not on GitHub or gh is missing.
func BranchPRs(repo string) map[string][]PullRequest {
	cmd := exec.Command("gh", "pr", "list", "--state", "all", "--author", "@me", "--limit", "100",
		"--json", "url,number,state,isDraft,headRefName")
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var prs []struct {
		URL         string `json:"url"`
		Number      int    `json:"number"`
		State       string `json:"state"`
		IsDraft     bool   `json:"isDraft"`
		HeadRefName string `json:"headRefName"`
	}
	if json.Unmarshal(out, &prs) != nil {
		return nil
	}
	res := map[string][]PullRequest{}
	for _, p := range prs {
		state := strings.ToLower(p.State)
		if state == "open" && p.IsDraft {
			state = "draft"
		}
		res[p.HeadRefName] = append(res[p.HeadRefName], PullRequest{URL: p.URL, Number: p.Number, State: state, Branch: p.HeadRefName})
	}
	return res
}

// ReviewPR is someone else's open pull request you could review.
type ReviewPR struct {
	Number    int
	Title     string
	URL       string
	Branch    string // head branch
	Author    string
	Draft     bool
	Requested bool // GitHub asks for your review
}

// ReviewablePRs lists the open pull requests of the repository that are not
// yours: those that ask for your review first, then the others, newest first.
func ReviewablePRs(repo string) ([]ReviewPR, error) {
	list := func(search string) ([]ReviewPR, error) {
		cmd := exec.Command("gh", "pr", "list", "--state", "open", "--limit", "100", "--search", search,
			"--json", "url,number,title,isDraft,headRefName,author")
		cmd.Dir = repo
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				return nil, fmt.Errorf("gh pr list: %s", msg)
			}
			return nil, fmt.Errorf("gh pr list: %w", err)
		}
		var prs []struct {
			URL         string `json:"url"`
			Number      int    `json:"number"`
			Title       string `json:"title"`
			IsDraft     bool   `json:"isDraft"`
			HeadRefName string `json:"headRefName"`
			Author      struct {
				Login string `json:"login"`
			} `json:"author"`
		}
		if err := json.Unmarshal(out, &prs); err != nil {
			return nil, err
		}
		res := make([]ReviewPR, 0, len(prs))
		for _, p := range prs {
			res = append(res, ReviewPR{Number: p.Number, Title: p.Title, URL: p.URL, Branch: p.HeadRefName, Author: p.Author.Login, Draft: p.IsDraft})
		}
		return res, nil
	}
	asked, err := list("review-requested:@me -author:@me")
	if err != nil {
		return nil, err
	}
	others, err := list("-author:@me")
	if err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	for i := range asked {
		asked[i].Requested, seen[asked[i].Number] = true, true
	}
	out := asked
	for _, p := range others {
		if !seen[p.Number] {
			out = append(out, p)
		}
	}
	return out, nil
}
