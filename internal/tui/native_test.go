package tui

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"cairn/internal/native"
	"cairn/internal/state"
)

func TestNativeDetail(t *testing.T) {
	t.Setenv("CAIRN_HOME", t.TempDir())
	m := fixture(t, 140, 40)
	m.all = m.chantiers
	m.cursor = 0
	d := m.nativeDetail()
	if d.Key != "YAK-861" || d.Card == nil || d.Card.Tone != "warn" || d.Card.Actions[0].Key != "v" {
		t.Fatalf("the plan to approve leads with its card and Valider: %+v", d.Card)
	}
	var ids []string
	for _, s := range d.Sections {
		ids = append(ids, s.ID)
	}
	if got := strings.Join(ids, " "); !strings.HasPrefix(got, "questions goal tasks side") {
		t.Errorf("a plan to approve shows questions, goal, tasks, side effects first: %s", got)
	}
	m.cursor = 3
	d = m.nativeDetail()
	if d.Card.Tone != "danger" || d.Sections[0].ID != "pr" || !d.Sections[0].PR.Checklist || len(d.Sections[0].PR.Failed) != 2 {
		t.Errorf("a broken CI shows in the card and the PR leads with its checklist: %+v", d.Sections[0])
	}
}

func TestNativeRequests(t *testing.T) {
	t.Setenv("CAIRN_HOME", t.TempDir())
	m := fixture(t, 140, 40)
	m.all = m.chantiers
	c := m.chantiers[0]
	if err := os.WriteFile(c.State.Path, []byte("---\nphase: plan\n---\n- [ ] Une\n\n## Effets de bord\n- [ ] Autres appelants\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := native.Send(native.Request{Key: "yak-861", Action: "side"}); err != nil {
		t.Fatal(err)
	}
	if err := native.Send(native.Request{Key: "YAK-788", Action: "key", Arg: "x"}); err != nil {
		t.Fatal(err)
	}
	reqs := native.Take()
	if len(reqs) != 2 || reqs[0].Action != "side" {
		t.Fatalf("requests come back oldest first: %+v", reqs)
	}
	if left, _ := os.ReadDir(native.RequestsDir()); len(left) != 0 {
		t.Error("taken requests are removed")
	}
	m, _ = m.runRequest(reqs[0])
	s, _ := state.Load(c.State.Path)
	if s == nil || !s.SideEffects[0].Done {
		t.Error("side ticks the side effect in the plan file")
	}
	m, _ = m.runRequest(reqs[1])
	if m.selected().Key != "YAK-788" || m.overlay != "close" {
		t.Errorf("key x selects YAK-788 and asks to confirm the close: %q %q", m.selected().Key, m.overlay)
	}
	if d := m.nativeDetail(); d.Overlay == nil || len(d.Overlay.Buttons) == 0 {
		t.Errorf("the confirmation is exported with its buttons: %+v", d.Overlay)
	} else {
		js, _ := json.Marshal(d.Overlay)
		t.Log(string(js))
	}
	m, _ = m.runRequest(native.Request{Action: "cancel"})
	if m.overlay != "" {
		t.Error("cancel closes the confirmation")
	}
	m, _ = m.runRequest(native.Request{Key: "YAK-1", Action: "key", Arg: "v"})
	if !strings.Contains(m.flash, "YAK-1") {
		t.Errorf("an unknown chantier is said, not acted on: %q", m.flash)
	}
}

func TestNativeScreens(t *testing.T) {
	t.Setenv("CAIRN_HOME", t.TempDir())
	m := fixture(t, 140, 40)
	m.all = m.chantiers
	m, _ = m.runRequest(native.Request{Action: "palette"})
	d := m.nativeDetail()
	if d.Palette == nil || len(d.Palette.Entries) == 0 {
		t.Fatal("ctrl+k exports its entries")
	}
	open := -1
	for i, e := range d.Palette.Entries {
		if e.Icon == "#" && strings.HasPrefix(e.Label, "YAK-712") {
			open = i
		}
	}
	m, _ = m.runRequest(native.Request{Key: "YAK-861", Action: "palette-run", Index: open})
	if m.overlay != "" || m.selected().Key != "YAK-712" {
		t.Errorf("a palette entry runs as the TUI's, and the palette closes: %q %q", m.overlay, m.selected().Key)
	}
	m.view = "board"
	if d := m.nativeDetail(); len(d.Board) != 6 || d.Board[5].Phase != "À relire" || d.Board[1].Phase != "Plan" || d.Board[1].Cards[0].Key != "YAK-861" {
		t.Errorf("the board has a column per phase: %+v", d.Board)
	}
	m, _ = m.runRequest(native.Request{Key: "YAK-800", Action: "select"})
	if m.view != "" || m.selected().Key != "YAK-800" {
		t.Error("selecting a card leaves the board for the chantier")
	}
	m, _ = m.runRequest(native.Request{Action: "key", Arg: "?"})
	if d := m.nativeDetail(); d.Overlay == nil || d.Overlay.Kind != "help" || len(d.Overlay.Lines) < 5 {
		t.Errorf("? exports the help: %+v", d.Overlay)
	}
}

// The window works the manual test as the TUI does: verdicts and notes
// stay drafts until sent, one step or all at once.
func TestNativeManual(t *testing.T) {
	t.Setenv("CAIRN_HOME", t.TempDir())
	m := selectKey(t, fixture(t, 140, 40), "YAK-800")
	c := m.selected()
	plan := "---\nphase: build\n---\n# YAK-800\n\n## Tester à la main\n- [ ] Clique → ok\n- [ ] Ouvre → rempli\n"
	if err := os.WriteFile(c.State.Path, []byte(plan), 0o644); err != nil {
		t.Fatal(err)
	}
	c.State, _ = state.Load(c.State.Path)
	run := func(r native.Request) {
		t.Helper()
		r.Key = "YAK-800"
		m, _ = m.runRequest(r)
	}
	run(native.Request{Action: "manual-ko", Index: 1})
	run(native.Request{Action: "manual-note", Index: 1, Text: "vide"})
	run(native.Request{Action: "manual-note", Index: 0, Text: "lent"})
	if m.manualAsk || m.manualSel != "" {
		t.Error("the window has its own box: nothing stays open in the engine")
	}
	sec := m.nativeSection(c, "manual")
	if sec.Pending != 2 || sec.Count != "0/2 · 1 ✗" || sec.Tasks[1].State != "ko" || sec.Tasks[1].Note != "vide" || !sec.Tasks[0].Pending || sec.Tasks[0].State != "todo" {
		t.Fatalf("drafts: %+v", sec)
	}
	if len(m.answered) != 0 {
		t.Fatal("nothing is sent before « envoyer »")
	}
	m, cmd := m.runRequest(native.Request{Key: "YAK-800", Action: "manual-sendall"})
	if cmd == nil || len(m.manualPending(c)) != 0 {
		t.Fatal("send all sends both")
	}
	if sec = m.nativeSection(c, "manual"); sec.Tasks[1].State != "reported" || sec.Tasks[1].Reported != "vide" || sec.Pending != 0 {
		t.Errorf("sent: %+v", sec.Tasks)
	}
	run(native.Request{Action: "manual-ok", Index: 1})
	run(native.Request{Action: "manual-reset", Index: 1})
	if s, _ := state.Load(c.State.Path); s.ManualSteps[1].Done {
		t.Error("reset unticks")
	}
}
