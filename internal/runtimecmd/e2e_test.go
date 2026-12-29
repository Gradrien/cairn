package runtimecmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"cairn/internal/api"
	"cairn/internal/jobs"
	"cairn/internal/model"
)

// The reference scenario, with the real binary, over real HTTP, killed for
// real. Only the model is a stand-in: a server that follows a script.
type bench struct {
	t    *testing.T
	bin  string
	home string
	run  *exec.Cmd
	log  bytes.Buffer
}

func (b *bench) cairn(args ...string) (string, error) {
	cmd := exec.Command(b.bin, args...)
	// No multiplexer, no git, no claude: the runtime needs none of them.
	cmd.Env = []string{"CAIRN_HOME=" + b.home, "PATH=/nowhere", "HOME=" + b.home, "CAIRN_RUNTIME_CONFIG=" + os.Getenv("CAIRN_RUNTIME_CONFIG")}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("cairn %v: %w: %s", args, err, errb.String())
	}
	return string(out), err
}

func (b *bench) must(args ...string) string {
	b.t.Helper()
	out, err := b.cairn(args...)
	if err != nil {
		b.t.Fatalf("%v\nruntime log:\n%s", err, b.log.String())
	}
	return out
}

func (b *bench) serve() {
	b.t.Helper()
	b.run = exec.Command(b.bin, "runtime", "serve")
	b.run.Env = []string{"CAIRN_HOME=" + b.home, "PATH=/nowhere", "HOME=" + b.home, "CAIRN_RUNTIME_CONFIG=" + os.Getenv("CAIRN_RUNTIME_CONFIG")}
	b.run.Stderr = &b.log
	if err := b.run.Start(); err != nil {
		b.t.Fatal(err)
	}
	for range 200 {
		if _, err := b.cairn("job", "capabilities"); err == nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	b.stop(syscall.SIGKILL)
	b.t.Fatalf("the runtime does not answer:\n%s", b.log.String())
}

func (b *bench) stop(sig syscall.Signal) {
	if b.run != nil {
		_ = b.run.Process.Signal(sig)
		_ = b.run.Wait()
		b.run = nil
	}
}

func newBench(t *testing.T, modelURL string) *bench {
	t.Helper()
	b := &bench{t: t, bin: filepath.Join(t.TempDir(), "cairn"), home: t.TempDir()}
	if out, err := exec.Command("go", "build", "-o", b.bin, "cairn").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b.must("runtime", "init")
	t.Setenv("CAIRN_HOME", b.home)
	if err := os.CopyFS(dir(), os.DirFS("../../examples/odyssey")); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	c.Addr = ln.Addr().String()
	c.Models["default"] = model.Config{Provider: "openai", Model: "script", BaseURL: modelURL}
	if err := save(c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.stop(syscall.SIGKILL) })
	return b
}

const toolTurn = `{"choices":[{"finish_reason":"tool_calls","message":{"content":"","tool_calls":[{"id":"1","type":"function","function":{"name":"stats_describe",
"arguments":"{\"groups\":[{\"name\":\"baseline\",\"values\":[0.412,0.431,0.405]},{\"name\":\"variant\",\"values\":[0.371,0.389,0.38]}]}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":20}}`

func finalTurn() string {
	src := `"sources":[{"label":"expérience","ref":"exp-demo","kind":"context","claim":"3 seeds"}]`
	text, _ := json.Marshal(`{"summary":"La variante fait mieux.","findings":[{"statement":"Loss plus basse","kind":"observation",` + src + `}],"proposed_changes":[{"id":"rec-1","target_type":"skill_assessment","target_id":null,"expected_version":null,"operation":"create","patch":{"skill_id":"skill-ablation","level":2,"rationale":"r","evidence_ids":["evidence-demo"]},"rationale":"r",` + src + `}]}`)
	return `{"choices":[{"finish_reason":"stop","message":{"content":` + string(text) + `}}],"usage":{"prompt_tokens":200,"completion_tokens":80}}`
}

func TestReferenceScenario(t *testing.T) {
	var calls atomic.Int32
	reached := make(chan struct{}, 9)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch n := calls.Add(1); {
		case n == 1:
			_, _ = io.WriteString(w, toolTurn)
		case n == 2: // the runtime dies while the model thinks
			reached <- struct{}{}
			<-r.Context().Done()
		case !strings.Contains(string(body), "welch_t"):
			http.Error(w, "the tool's answer was lost in the crash", http.StatusBadRequest)
		default:
			_, _ = io.WriteString(w, finalTurn())
		}
	}))
	defer srv.Close()
	b := newBench(t, srv.URL+"/v1")
	b.serve()

	var a struct {
		ID string `json:"job_id"`
	}
	if err := json.Unmarshal([]byte(b.must("job", "submit", "../../examples/odyssey/request.json")), &a); err != nil {
		t.Fatal(err)
	}
	<-reached
	b.stop(syscall.SIGKILL)
	b.serve()

	// Asking again, as a client that missed the answer would, finds the same job.
	var r api.Result
	if err := json.Unmarshal([]byte(b.must("job", "submit", "../../examples/odyssey/request.json", "--wait")), &r); err != nil {
		t.Fatal(err)
	}
	if r.JobID != a.ID || r.State != jobs.Succeeded || !strings.Contains(string(r.Output), "exp-demo") || *r.Usage.ToolCalls != 1 {
		t.Fatalf("%+v", r)
	}
	if r.Usage.InputTokens != nil {
		t.Fatal("a model call was lost: the total is not known")
	}
	if n := calls.Load(); n != 3 {
		t.Fatalf("%d model calls: the finished one must not be made again", n)
	}
	events := b.must("job", "events", a.ID)
	if strings.Count(events, `"tool.started"`) != 1 || !strings.Contains(events, `"crash":true`) {
		t.Fatal(events)
	}
}

func TestCancelAndCleanStop(t *testing.T) {
	reached := make(chan struct{}, 9)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		reached <- struct{}{}
		<-r.Context().Done()
	}))
	defer srv.Close()
	b := newBench(t, srv.URL+"/v1")
	b.serve()
	b.must("job", "submit", "../../examples/odyssey/request.json")
	<-reached
	b.stop(syscall.SIGTERM)
	b.serve()
	<-reached // taken up again by itself
	var l struct {
		Jobs []struct {
			ID string `json:"job_id"`
		}
	}
	if err := json.Unmarshal([]byte(b.must("job", "list", "--state", "running")), &l); err != nil || len(l.Jobs) != 1 {
		t.Fatal(l, err)
	}
	b.must("job", "cancel", l.Jobs[0].ID)
	if ev := b.must("job", "events", l.Jobs[0].ID, "--follow"); !strings.Contains(ev, `"job.cancelled"`) || strings.Contains(ev, `"crash"`) {
		t.Fatal(ev)
	}
}

func TestConfig(t *testing.T) {
	t.Setenv("CAIRN_HOME", t.TempDir())
	if err := initConfig(); err != nil {
		t.Fatal(err)
	}
	if err := initConfig(); err == nil {
		t.Fatal("init must not overwrite a configuration")
	}
	c, _ := load()
	c.Addr = "0.0.0.0:7717"
	if err := save(c); err != nil {
		t.Fatal(err)
	}
	if _, err := load(); err == nil {
		t.Fatal("open to the network without TLS")
	}
	c.Addr = "127.0.0.1:7717"
	_ = save(c)
	if err := addClient([]string{"odyssey", "--workspace", "a,b"}); err != nil {
		t.Fatal(err)
	}
	if err := addClient([]string{"bad name", "--workspace", "a"}); err == nil {
		t.Fatal("bad client name")
	}
	c, err := load()
	if err != nil || len(c.Clients) != 1 || len(c.Clients[0].Workspaces) != 2 {
		t.Fatalf("%+v %v", c.Clients, err)
	}
}

// The runtime serves any client: it must know nothing of cairn's screens,
// multiplexers or tickets, nor of the applications that use it.
func TestRuntimeStandsAlone(t *testing.T) {
	for _, p := range []string{"schema", "model", "tool", "agent", "jobs", "api"} {
		out, err := exec.Command("go", "list", "-deps", "cairn/internal/"+p).Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range strings.Fields(string(out)) {
			switch strings.TrimPrefix(d, "cairn/internal/") {
			case "schema", "model", "tool", "agent", "jobs", "api":
			default:
				if strings.HasPrefix(d, "cairn/") || strings.Contains(d, "charmbracelet") {
					t.Errorf("%s depends on %s", p, d)
				}
			}
		}
		files, _ := filepath.Glob("../" + p + "/*.go")
		for _, f := range files {
			data, _ := os.ReadFile(f)
			if !strings.HasSuffix(f, "_test.go") && strings.Contains(strings.ToLower(string(data)), "odyssey") {
				t.Errorf("%s names an application", f)
			}
		}
	}
}

// A server's configuration comes with its image: apart from the data, and
// read-only.
func TestConfigApartFromData(t *testing.T) {
	b := newBench(t, "http://127.0.0.1:1/v1")
	conf := filepath.Join(t.TempDir(), "conf")
	if err := os.CopyFS(conf, os.DirFS(dir())); err != nil {
		t.Fatal(err)
	}
	b.home = t.TempDir()
	t.Setenv("CAIRN_HOME", b.home)
	t.Setenv("CAIRN_RUNTIME_CONFIG", conf)
	if err := os.Chmod(conf, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(conf, 0o700) })
	b.serve()
	b.must("job", "submit", "../../examples/odyssey/request.json")
	if es, _ := os.ReadDir(filepath.Join(b.home, "runtime", "jobs")); len(es) != 1 {
		t.Fatal("the job is not with the data")
	}
	if _, err := os.Stat(filepath.Join(conf, "jobs")); err == nil {
		t.Fatal("the runtime wrote in its configuration")
	}
}
