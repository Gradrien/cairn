<div align="center">

# cairn

**Know where every ticket stands, without leaving herdr.**

cairn is a mouse-driven TUI that sits next to [herdr](https://herdr.dev).
herdr tells you which agent is working, waiting or asleep. cairn tells you **where the work is**:
the ticket's phase, the plan, the proofs, the PR, and what is waiting for your decision.

One command to remember. Everything else is a button.

<img src="docs/overview.png" alt="cairn: chantiers on the left, the selected ticket's phase, tasks and proofs on the right" width="100%">

</div>

---

<sub>LESS CHECKING IN</sub>

### Stop babysitting terminals.

With five agents on five tickets, herdr shows you five panes. You still have to open each one to find out
whether it is planning, building, stuck on a question, or done and waiting for you.

cairn reads every ticket's state and puts the answer on one screen. The tickets that need you come first,
under **Attend ta décision** ("waiting for your decision"), with the exact thing to decide and the button that decides it.

---

<sub>FROM TICKET TO MERGE</sub>

### Track every ticket end to end.

A ticket in cairn is a **chantier** (French for a work site). It ties together:

- the **ticket**: title, status, priority, estimate, from **Linear**, **your own tracker**, or **no tracker at all**
  (the ticket is born in cairn from a title);
- its **git worktree** and its own **herdr workspace**;
- its **agents**, wherever they run;
- its **plan file**, `~/.cairn/chantiers/ENG-123.md`, which the agents keep up to date: phase, tasks, side effects, proofs,
  open questions, what they are waiting for;
- its **pull request**: CI, review, conflicts, comments.

Every chantier moves through **Plan → Build → Review → Shipped**, and cairn shows where it is and since when.

<img src="docs/plan.png" alt="A chantier waiting for a decision: the card with its buttons, an open question to answer, tasks with the done ones folded" width="100%">

**Several projects, one screen.** cairn follows as many repositories as you like (`cairn add` in each), each with its
own tracker: your work project on Linear, a side project with no tracker at all. Every ticket key says which project it
belongs to (`ENG-42`, `WEB-7`).

**Start any ticket.** Your open tickets are already listed. `Nouveau ticket` ("new ticket") starts any other: type its
number, or pick one nobody has; it is assigned to you and its plan starts right away. In a project without a tracker,
type a title instead: cairn numbers it (`WEB-8`) and the plan starts. `tab` switches the project.

**Plan with one click.** `Planifier` creates the worktree and its herdr workspace, starts Claude, and asks for a plan
sized to the ticket. Plans always list their **side effects**: other callers, screens, data, emails. Each one must be
checked off before the PR counts as ready.

**Everything is a ticket, an agent, or code.** Whatever you want to do on a chantier is about one of three
things, and each has its menu: **`T` Ticket** (approve, answer, status, tracker, close), **`A` Agent** (go to it,
start one, plan, start afresh), **`C` Code & PR** (diff, test here, push, open the PR, fix the CI, comments). The
footer shows what the chantier waits for, then the three menus; `?` lists every key, `ctrl+k` finds any action.

**Start an agent whenever you want.** `g` starts an agent on the selected ticket, at any phase: **to plan** (as
`p`), **free**, with no plan: you tell it what to do in its pane, or, on someone else's PR, **to review it** (as `w`
from the list of PRs to review). A ticket without a worktree gets one; a ticket
that has one gets a new herdr workspace on it, next to the agents already there. A free agent still has its
chantier file, so the push, the PR and the merge stay yours.

**Approve with one click.** When the plan is ready, the chantier jumps to the top. A card at the top of its detail says
what it waits for and since when, with the buttons that do it. Answer the open questions right under them (`› répondre`,
or `e`): a question with options opens as a list, like the agent's own questions, with its recommendation marked;
pick one, or answer in your own words. Press `Valider`, and the agent starts building.

**The screen follows the phase.** While planning, the questions, tasks and side effects come first. While building, what
is in progress and what is left; finished tasks fold away. Before a push, the side effects still to check. In review, the
merge checklist.

---

<sub>NOTHING SHIPS WITHOUT YOU</sub>

### A human go-ahead before every push, and another for the PR.

Agents never push or open a PR on their own. When the work is ready, the agent stops and asks
(*Prêt à pousser*, "ready to push"). You press **Pousser** ("push"), check what will leave (commits,
files, side effects still open), and confirm: cairn pushes that commit itself, the repo's pre-push hook included, so no
agent (nor Claude Code's auto mode) stands in between. Or just tell the agent in the chat: "push". A hook reads your message and
allows it the same way (cairn's own messages to the agent never count). The go-ahead covers **the commit you
reviewed** and its retries.

**Pushing does not open the PR.** You can push a branch early (to share it, run a preview, try the CI) and open the PR
later with its own button, **Ouvrir la PR** (`P`, "open the PR"), or when the agent asks for it (*Prêt à ouvrir la PR*).
Once the PR is open, later pushes (CI fixes, review feedback) pass freely: from then on you review on the PR. Merging
is always yours.

This is enforced, not just requested. Claude Code hooks (`cairn guard`) block `git push` until the push is allowed,
`gh pr create/ready` until the PR is, and `gh pr merge` always. Unfinished work stays off your reviewers' inbox.

---

<sub>READY FOR REVIEW</sub>

### Everything you need to get it merged.

<img src="docs/pr.png" alt="PR tracking: CI, review, conflicts, merge checklist, history and agents" width="100%">

- **Tick a side effect yourself.** Checked the behaviour by hand? Click the side effect in the detail: cairn ticks it
  in the plan (the agent sees it and never unticks it) and the merge checklist counts it. Another click unticks it.
- **Merge checklist.** Tasks done, side effects checked, CI green, review approved, no conflicts, not a draft.
  The list shows `✓ prêt` when everything passes and `✗ CI` when a check breaks.
- **Fix the CI.** When a check fails, `Corriger la CI` fetches the failing steps' logs and hands them to the agent.
- **History.** Every phase change and every decision (plan approved, push allowed, feedback sent) is logged, so you
  can see how long a chantier has been sitting in review.
- **New since your visit.** A cyan `●` marks the chantiers that moved since you last looked: a phase change, or
  someone (an automated reviewer included) commenting or reviewing the PR. The detail lists it, with the review's
  verdict, and the PR conversation opens on the first new message. A chantier counts as seen once you leave it after a
  look of a couple of seconds; your own comments and CI bots are not news.
- **Notifications.** herdr notifies you when a chantier is waiting for you, when the CI breaks, when a review requests
  changes or approves, and when a chantier ships.
- **The tracker follows.** A tracked ticket moves to *In Progress* when its plan starts; the tracker's
  GitHub integration takes it from there. Without a tracker, there is nothing to keep in step.
- **Shipped tickets clean up after themselves.** When the PR is merged (GitHub's word, not only the tracker's), the
  chantier leaves the list and cairn removes its worktree and herdr workspace and archives its plan. It only does so
  when nothing can be lost: no uncommitted change, no commit missing from GitHub, no agent at work. Otherwise the
  chantier stays in view with the reason, and **Fermer le chantier** (`x`, "close the ticket") closes it by hand: it
  shows what would be lost (uncommitted files, commits not on GitHub, agents still working), then removes the worktree,
  the herdr workspace and its agents, and archives the plan. Shipped chantiers stay one click away (`› N livré(s)`).

**Know how it was built.** The agent keeps a `## Comment ça marche` section in the plan while it builds: the overall
flow, then each mechanism with what you see, where it lives in the code, when it runs, and where its data lives
(persisted or not). `i` opens it full screen, so you can answer questions on the ticket without reading the diff. Missing
something? Type a question there: the agent checks the code and answers in that section, so the answer stays with the
ticket. Once a ticket ships and its plan is archived, it stays readable: `ctrl+k`, its number or `livré`, and
you get how it was built (or, for older tickets, the plan of what was done).

**Know what it cost.** cairn reads Claude Code's own transcripts (`~/.claude/projects/`) for the agents that worked
in a chantier's worktree, subagents included, and shows a `Coût` section: the total at API rates, the share of each
model, of each phase and of each subagent, and how much of it was re-read context. The list shows the total next to
each chantier at work, and the Agents section what each agent did last. On a Claude subscription nothing is billed per
token: read it as an API equivalent, to compare chantiers and see what weighs.

**Spend less on each ticket.** What costs most on a chantier is not what the agent writes but what it re-reads:
everything it has read stays in its context and is sent again at every turn. cairn installs two subagents on a light
model (Haiku) that read in its place and hand back only what matters. **`cairn-explorer`** (read only) searches the
repository: callers, screens, data, permissions, jobs, side effects; it answers with `file:line`, and the plan's side
effects come from it. **`cairn-runner`** runs the tests, the build and the lint, and reads the logs of a failing CI;
it answers with the verdict, the failures and a proof line for the plan, and fixes nothing. The skill says when to
delegate and when not to (the plan, the questions, the decisions and the code stay with the main agent), and cairn's
own prompts (plan, build, *Corriger la CI*) point to them. The `Coût` section shows what each one cost. A project can also pick models by phase: `model_plan` and `model_build` (settings `s`) start
the planning agent and the building agent on them (`claude --model`), for instance a strong model to plan and `sonnet`
to build. Empty by default: Claude's own default.

**A new agent rather than a heavy one.** An agent's context grows with everything it reads, and it is all sent
again at every turn. Instead of compacting it, cairn hands the chantier to a new agent: the plan is the chantier's
memory and git holds the code. When you approve a plan, the agent that planned stops and a new one builds, started on
`model_build` if set. During the build, the Agents section shows the context size; past 120 k, the list says so and
**Repartir à neuf** (`R`, "start afresh") asks the agent to write a `## Reprise` (where it is, what failed, the traps,
the next step), then, once it is written and the agent stopped, starts the new agent from the plan, the handoff and git.
Questions on how it works (`i`, then `e`) go to a short-lived agent of their own (`claude -p` on Sonnet, read only): it
reads the code and cairn writes its answer under `### Questions posées`, without interrupting the agent at work. Shipped
tickets can be asked too: it reads the main checkout.

**Try it yourself.** When the change can be tried by hand, the agent writes a `## Tester à la main` section: what to
start, then short steps, each an action and what you should see ("Click Export → a `freelances.csv` downloads, with a
Model column"). The detail shows it before the push and in review. Click a step once you tried it: *ça marche* ticks it
in the plan, *ça ne marche pas* marks it failing and opens a box for what you see instead, and *note* keeps a remark on
any step. Nothing reaches the agent until you say so: *envoyer cette étape* sends one step, *tout envoyer* sends every
failing step and note in a single message once you are through, so it fixes the code (or the step). Notes not sent yet
survive a restart. `h` puts the branch in your main checkout to run it there.

---

<sub>THE REVIEW LOOP</sub>

### Read the PR in the terminal. Send feedback to the agent in one click.

<img src="docs/comments.png" alt="PR conversation rendered as markdown, with a send-to-agent button on each comment" width="100%">

`Commentaires` opens the whole PR conversation full screen: description, comments, reviews, inline comments with
their `file:line`. Markdown is rendered and bot noise is folded away.

- **`[→ agent]`** on any comment sends it to the chantier's agent. The agent adds it as a task, fixes it locally,
  and asks for the next push. If it disagrees, it raises a question in the plan instead.
- **Images in the terminal.** Screenshots in the PR, private GitHub attachments included, are downloaded and shown inline
  through the Kitty graphics protocol (Ghostty, Kitty, WezTerm). Proof captures in the plan open the same way.
- **Broken image links are flagged.** Agents often write `./capture.png`, which GitHub resolves to a dead `/pull/` URL.
  cairn marks those links as broken, and the cairn skill tells agents not to write them.

---

<sub>INSIDE HERDR</sub>

### Part of herdr, not another window.

- cairn lives in **its own herdr workspace**. Click `cairn` in herdr's sidebar or press `prefix+a` to toggle between
  cairn and where you were.
- herdr's sidebar shows each workspace's phase, and under cairn, how many chantiers are waiting for you.
- `enter` on a chantier jumps straight to its agent's pane. `d` opens the branch's diff (browsediff when installed,
  `git diff` otherwise, or any command you set).
- An agent started outside a chantier can be **attached** with one click. cairn names it after the ticket.
- A herdr plugin brings cairn back every time herdr starts.

**Or inside Rex.** cairn also runs in [Rex](https://www.superlogical.com/rex), Superlogical's multiplexer
(`./install.sh --rex`). It uses whichever of the two it is running in. To pick one yourself, set `"mux": "rex"` in
`~/.cairn/config.json` or `CAIRN_MUX=rex`. Under Rex:

- every chantier gets **its own Rex session**, named after the ticket. Its label carries the phase (`YAK-12 · build 2/5`),
  which is the closest thing Rex has to herdr's sidebar rows. Sessions you named yourself keep their name;
- agents are the blocks running Claude Code, Codex and others. Their state (working, waiting, done) is the one they
  report to Rex themselves (OSC 7501), so nothing has to be scraped from the screen;
- `ctrl+b a` (an action written to `~/.config/rex/cairn.lua`) toggles between cairn's session and where you were;
- jumping to an agent from cairn's list switches the app's session only when **Remote Control** is on in Rex's
  settings (Rex Server). Without it, cairn still focuses the agent's block inside its session.

**Or inside the Herdr app.** cairn also runs in the [Herdr app](https://herdr.dev), herdr's desktop window over
herdr-core (`./install.sh --herdr-app`). Inside one of its terminals cairn picks it by itself; elsewhere, set
`"mux": "herdr-app"` in `~/.cairn/config.json` or `CAIRN_MUX=herdr-app`. In the Herdr app:

- every chantier gets **its own Herdr space**, named after the ticket, with the phase in its name (`YAK-12 · build 2/5`),
  as under Rex. Spaces you named yourself keep their name;
- agents are the terminals running Claude Code, Codex and others, with the state they report to herdr-core (OSC 7501).
  cairn names an agent with an `hc` label (`cairn.agent`) and gives its tab the same name;
- **cairn sits in the sidebar**, between Spaces and Agents, drawn by the app in its own look
  (`~/.config/herdr-app/mods/cairn`): the chantiers by section (waiting for you, in progress, to plan), each with its
  phase and tasks, and a dot for its agents' live status. A click goes to the chantier's agent (or its space), hovering
  shows the detail, and `Ouvrir` opens the full cairn. The TUI writes this list to `~/.cairn/cache/board.json` when it
  changes. Herdr's own layout is read-only, so the install writes a copy of it with the cairn section,
  `layouts/cairn.json`, and switches to it (`cmd+shift+l` switches layouts); running the install again makes it
  anew from Herdr's current layout;
- **Fully native (option).** With `"ui": "native"` in `~/.cairn/config.json`, no TUI shows in the app: cairn's
  engine, `cairn serve`, runs out of sight (a terminal no space shows, started by `cairn ensure`, which the sidebar
  runs when the app starts), and a click on a chantier opens it in the app's right panel, next to Files and Changes
  (`~/.config/herdr-app/mods/cairn-detail`). The panel draws the card and its buttons, the phase, push and PR, the
  sections in the order the phase calls for, the PR conversation (images open in the browser, `→ agent` sends a
  comment), how it works (with a question for an agent aside), and confirmations in place. Click the panel and every
  key of the TUI works there; its footer shows the screen's buttons with their key. The engine writes what the panel
  shows to `~/.cairn/cache/detail.json` and runs what it asks with `cairn do TICKET ACTION`, the same code as the
  TUI's keys and clicks, so both behave alike. `cmd+shift+a` then opens the panel;
- otherwise `cmd+shift+a` toggles between cairn's space (the TUI) and where you were. The key opens a small mod written to
  `~/.config/herdr-app/mods/cairn-toggle`, which runs `cairn open`;
- notifications are the system's (macOS).

Everything works with the mouse: click to select, click again to jump to the agent, scroll anywhere, hover the
buttons, hover a chantier to read its agents' state, drag over text to copy it (it keeps to the pane it started in; `esc`
clears the highlight). Each button also has a key, shown on it.

The bottom bar only shows what can be done for the selected chantier, the expected action first. Everything else is one
key away: `ctrl+k` searches every ticket and every action (`val 861`), `?` lists the keys, `/` filters the list, `t`
shows the chantiers as a board by phase, `\` folds the list away so the detail gets the whole width. In a narrow pane, cairn shows one pane at a time (`tab` and `esc` switch).

<img src="docs/board.png" alt="The board: chantiers by phase, the ones waiting for you outlined in orange" width="100%">

---

<sub>FOR APPLICATIONS</sub>

### A headless agent runtime, in the same binary.

`cairn runtime serve` lets an application submit work to an agent over a local HTTP API: durable jobs that survive a
crash, budgets, cancellation, and answers checked against a JSON Schema. It needs no herdr, project or terminal, and it
is young: read-only tools, no approvals or MCP yet. See [docs/runtime](docs/runtime/README.md) (in French).

---

<sub>GET STARTED</sub>

### Your first chantier in three steps.

**1. Install.** You need Go, `gh` logged in (`gh auth login`) and herdr (or the Herdr app: `./install.sh --herdr-app`, or Rex: `./install.sh --rex`).

```sh
git clone https://github.com/Gradrien/cairn.git && cd cairn
./install.sh --herdr
```

The first run asks for a first repository and its tracker. Add more at any time, from inside each repository:

```sh
cairn add                              # no tracker: tickets are born in cairn (WEB-1, WEB-2…)
cairn add --tracker linear --key ENG   # Linear team ENG; export LINEAR_API_KEY (a personal API key)
cairn projects                         # what cairn follows
```

Another tracker plugs in by implementing the small `Tracker` Go interface in `internal/tracker`: list your tickets,
fetch one, take it, start it.

`install.sh` also installs the binary, the `cairn` skill for agents, the push guard hook, the herdr plugin, the sidebar
button and `prefix+a`. Run it again after every `git pull`. It also restarts the running cairn.

**Updates.** Every hour, cairn asks GitHub (through `gh`) whether `main` has moved past the commit it was installed from.
If so, it shows what changed, commit by commit, and offers to update: `U` pulls `main` into your clone, runs
`install.sh` (tests included) and starts the new cairn in the same pane; `Plus tard` asks again tomorrow, with a
reminder in the header. Nothing installs without you. A clone off `main` or with local edits is never offered an update;
`CAIRN_NO_UPDATE_CHECK=1` turns the check off.

**2. Plan a ticket.** Open cairn from herdr's sidebar, pick one of your tickets and press `Planifier`, or press
`Nouveau ticket` for any other (or, without a tracker, to write one).

**3. Approve with evidence.** Approve the plan, follow the build, read the proofs, allow the push, then answer the
review from the PR view.

---

<details>
<summary><b>Keys</b></summary>

| Key | Button | Action |
|---|---|---|
| `T` `A` `C` | Ticket ▾ · Agent ▾ · Code & PR ▾ | what can be done on the selected chantier's ticket, agents, or code and PR |
| `g` | Lancer un agent… | start an agent on the ticket, at any phase: to plan, free (no plan), or to review someone else's PR |
| `w` | relire une PR | pick a PR of someone else to review: an agent reads it and writes a draft review you post |
| `enter` | Aller à l'agent | jump to the chantier's agent (the one waiting first) |
| `d` | Diff | the branch's diff (`<base>...HEAD`): browsediff, `git diff`, or the project's `diff` command |
| `p` | Planifier | start an agent that writes the plan (creating the worktree and workspace if the ticket has none) |
| `n` | Nouveau ticket | start a ticket outside your list: type its number or pick an unassigned one; without a tracker, type its title (`tab`: other project) |
| `v` | Valider | approve what is waiting (plan approved → Build) |
| `e` | Répondre | answer the plan's open questions; the answer goes to the agent |
| `a` | Pousser | review what will leave, then cairn pushes that commit itself, pre-push hook included (the agent may retry it; free once the PR is open) |
| `x` | Fermer le chantier / Abandonner | on a shipped ticket: see what would be lost, then remove its worktree and archive its plan. On a ticket you no longer take (not shipped, with a plan or a worktree): the same, its branch, PR and ticket left as they are |
| `h` | Tester ici | try the chantier in your main checkout, where the env, secrets, packages and running stack already are: it moves to the branch's last commit (detached), your uncommitted changes there are stashed; `h` again catches up with new commits, then puts the checkout back and restores them |
| `U` | Mettre à jour | see what changed on `main` since your install, then update and restart cairn |
| `c` | Commentaires | PR conversation and images |
| `f` | Corriger la CI | send the failing CI logs to the agent (shown when CI fails) |
| `o` | Ticket | open the ticket in its tracker |
| `ctrl+k` | palette | search every ticket and action |
| `?` | aide | every key |
| `t` | tableau | board view: chantiers by phase (`←` `→` `↑` `↓`, `enter` opens the detail) |
| `/` | | filter the list (`esc` clears) |
| `tab` | | list ⇄ detail; with the detail focused, `j` `k` scroll it |
| `\` | replier la liste | fold the list away, the detail takes the width; `\`, `esc` or `←` bring it back |
| `space` `pgup` | | scroll the detail by a page |
| `[` `]` | | previous / next section of the detail |
| `z` | | unfold / fold everything in the detail |
| `s` | | settings: projects, repositories, keys, trackers |
| `l` | | switch the interface language |
| `r` | | refresh |
| `q` | | back to the previous herdr workspace |

In the PR view: `i` images, `b` bots, `o` open on GitHub, `esc` back. In the image viewer: `←` `→`, `o` open in
Preview, `q` back.

</details>

<details>
<summary><b>Configuration</b></summary>

`~/.cairn/config.json`, written by `cairn add` and by the **settings screen** (`s` in cairn): change a project's
repository, key or tracker, add or remove a project, each change checked and applied at once. cairn opens on that
screen when the config cannot work. One entry per project; only `repo` is required:

```json
{
  "lang": "fr",
  "projects": [
    { "name": "web", "repo": "~/code/web", "key": "WEB", "tracker": "local" },
    { "name": "work", "repo": "~/code/app", "key": "ENG", "tracker": "linear", "diff": "git difftool -d {base}...HEAD" }
  ]
}
```

| Project key | Default |
|---|---|
| `repo` | the main checkout; its worktrees are the chantiers |
| `key` | the ticket prefix, and the team key in the tracker (default: the folder name, `WEB`) |
| `name` | the key in lower case |
| `tracker` | `local` (no tracker), `linear`, or the name of another tracker built in |
| `credentials` | a `KEY=VALUE` file with the tracker's token. Linear: `LINEAR_API_KEY` (the environment variable wins) |
| `assignee` | your handle, for trackers that need one (default: guessed from your git email) |
| `web` | the base URL of issue pages, for trackers that do not give their own (Linear does) |
| `branch_prefix` | `<assignee>/` |
| `base` | the remote's default branch (`origin/main`) |
| `worktree_parent` | the folder that contains `repo` |
| `agent_kind` | `claude` (also settable for every project at the top level) |
| `model_plan`, `model_build` | the model the planning agent and the building agent start on (`claude --model`): `opus`, `sonnet`… (empty: Claude's default; also settable at the top level) |
| `diff` | the command `d` runs in the worktree, `{base}` replaced (also settable at the top level) |

At the top level, `lang` is `fr` or `en` (the `l` button sets it). `prices` overrides or completes the API rates
of the `Coût` section, in dollars per million tokens, by model id prefix:
`"prices": { "claude-opus-5-5": { "input": 4, "output": 20, "cache_read": 0.2, "cache_write_5m": 5, "cache_write_1h": 8 } }`. A config from before projects (`repo`, `team`,
`assignee` and tracker settings at the top level) still works as one project; `cairn add` rewrites it in the new
form. If a `repo` is wrong, cairn says so on startup and points to the file.

</details>

<details>
<summary><b>How it works</b></summary>

- **Plan files.** Agents keep `~/.cairn/chantiers/<TICKET>.md` up to date through the `cairn` skill (`skill/SKILL.md`):
  front matter (`phase`, `attente`, `push`), a summary, tasks (`[ ]`, `[~]`, `[x]`), `## Questions`,
  `## Effets de bord` (side effects), `## Tester à la main` (manual test steps), `## Preuves` (proofs). cairn reads
  it as an outline: what is written under an item (sub-items, indented paragraphs, code) stays with it, however the
  agent indents it. `cairn sync` also checks the plan of the current ticket and tells the agent what cairn could not
  show as meant (an option without a key, a choice with no recommendation…), the way a tool call that does not match
  its schema is sent back to the model.
- **Matching.** A worktree belongs to a ticket when its branch contains the key (`eng-123`), with the prefix of the
  project whose repository it is. An agent belongs to it when it works in that worktree, or when its name or title
  mentions the ticket. A PR belongs to it when the tracker links them, or when it comes from the chantier's branch.
- **Phase.** Read from the plan file. Without one, an open PR means Review and a worktree means Build. Merged PRs mean Shipped.
- **Reviews.** A chantier whose PRs are all someone else's (none in `gh pr list --author @me`) is a review, not
  something you ship: it sits in its own *À relire* section of the list, in the Herdr app's panel and in its own
  board column, and says *Relecture* instead of its phase.
  Since you did not write it, `m` (*Lister les tests*) has a short-lived agent read the PR's description and diff,
  plus the code around it, and write the steps to try by hand under `## Tester à la main` of a plan file kept for
  the review. You tick them like any other; a step that fails keeps what you saw under it, for your review comments.
- **Starting a review.** `w` (or *Relectures* in the new ticket screen, `ctrl+r` there) lists the open PRs that are
  not yours, those that ask for your review first. Picking one fetches `refs/pull/<n>/head` (forks included), makes a
  worktree on it (branch `cairn-review/<key>`, key from the ticket the PR names, else `KEY-PR<n>`) and asks an agent
  for a draft review in `~/.cairn/chantiers/<KEY>.review.md` (`verdict:`, the summary, then `## Commentaires` with
  `` `path:line` `` items). Nothing goes to GitHub until you click *Poster la review*: cairn posts one GitHub review
  with the comments on their lines (in its text when GitHub refuses a line), then puts the chantier away.
- **Data.** herdr's socket API for agents and workspaces, the tracker's API for tickets (Linear's GraphQL API,
  another tracker's API, or the chantier files themselves), `gh` for PRs, CI and images.
  Claude Code's transcripts for what the agents consumed (read incrementally, never written).
  History in `~/.cairn/chantiers/<TICKET>.log`, caches in `~/.cairn/cache/`, archives in `~/.cairn/archive/`.
- **Subagents.** `agents/cairn-explorer.md` and `agents/cairn-runner.md`, linked into `~/.claude/agents` by
  `install.sh`: Claude Code subagents on Haiku, their rules in the files, when to use them in the skill.
- **Push guard.** A Claude Code `PreToolUse` hook on Bash. Allowing writes `push: autorisé <commit>` in the plan; the
  hook lets pushes and `gh pr` commands through while the branch's HEAD is that commit. Once the branch has an open PR
  (`gh pr view`), pushes pass whatever the commit; `gh pr merge` still needs the allowance. Claude sessions opened before the install pick the hook up after a restart.

</details>

The interface speaks **French and English**: the `English` / `Français` button (`l`) switches it live and remembers
your choice (`"lang"` in the config). The screenshots above are in French.
