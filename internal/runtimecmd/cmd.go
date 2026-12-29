package runtimecmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"cairn/internal/api"
	"cairn/internal/i18n"
	"cairn/internal/jobs"
)

func usageRuntime() error {
	return errors.New(i18n.T(`usage :
  cairn runtime init                             écrit la configuration de départ
  cairn runtime serve                            lance le runtime (Ctrl-C l'arrête proprement)
  cairn runtime client NOM --workspace W[,W2]    crée le jeton d'une application cliente`,
		`usage:
  cairn runtime init                             writes a starting configuration
  cairn runtime serve                            runs the runtime (Ctrl-C stops it cleanly)
  cairn runtime client NAME --workspace W[,W2]   creates a client application's token`))
}

// Runtime is cairn runtime ….
func Runtime(args []string, version string) error {
	if len(args) == 0 {
		return usageRuntime()
	}
	switch args[0] {
	case "init":
		return initConfig()
	case "serve":
		return serve(version)
	case "client":
		return addClient(args[1:])
	}
	return usageRuntime()
}

func initConfig() error {
	if _, err := os.Stat(file()); err == nil {
		return fmt.Errorf(i18n.T("%s existe déjà", "%s already exists"), file())
	}
	for _, d := range []string{"agents", "contracts"} {
		if err := os.MkdirAll(filepath.Join(confDir(), d), 0o700); err != nil {
			return err
		}
	}
	if err := save(defaults()); err != nil {
		return err
	}
	fmt.Printf(i18n.T("✓ %s écrit. Ajoute un modèle dans \"models\", un agent dans agents/ et un contrat dans contracts/ (voir docs/runtime/README.md).\n",
		"✓ %s written. Add a model under \"models\", an agent in agents/ and a contract in contracts/ (see docs/runtime/README.md).\n"), file())
	return nil
}

func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return "cairn_" + hex.EncodeToString(b)
}

func addClient(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return usageRuntime()
	}
	fs := flag.NewFlagSet("client", flag.ContinueOnError)
	ws := fs.String("workspace", "", "")
	if err := fs.Parse(args[1:]); err != nil || *ws == "" || fs.NArg() > 0 {
		return usageRuntime()
	}
	c, err := load()
	if err != nil {
		return err
	}
	tok := newToken()
	for _, cl := range c.Clients {
		if cl.Name == args[0] {
			return fmt.Errorf(i18n.T("le client %s existe déjà : retire-le de %s pour lui donner un autre jeton", "client %s already exists: remove it from %s to give it another token"), args[0], file())
		}
	}
	c.Clients = append(c.Clients, api.Client{Name: args[0], TokenSHA256: api.HashToken(tok), Workspaces: strings.Split(*ws, ",")})
	if err := save(c); err != nil {
		return err
	}
	// Read back: a bad name must not wait for the next start to show.
	if _, err := load(); err != nil {
		c.Clients = c.Clients[:len(c.Clients)-1]
		return errors.Join(err, save(c))
	}
	fmt.Fprintln(os.Stderr, i18n.T("Jeton à donner à l'application, montré une seule fois (redémarre le runtime pour l'activer) :",
		"Token for the application, shown only once (restart the runtime to enable it):"))
	fmt.Println(tok)
	return nil
}

// localToken is what cairn's own commands use; made on first start.
func localToken() (string, error) {
	data, err := os.ReadFile(tokenFile())
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir(), 0o700); err != nil {
			return "", err
		}
		t := newToken()
		return t, os.WriteFile(tokenFile(), []byte(t+"\n"), 0o600)
	}
	t := strings.TrimSpace(string(data))
	if err == nil && t == "" {
		err = fmt.Errorf("%s is empty", tokenFile())
	}
	return t, err
}

func serve(version string) error {
	c, err := load()
	if errors.Is(err, os.ErrNotExist) {
		return errors.New(i18n.T("le runtime n'est pas configuré : lance « cairn runtime init »", "the runtime is not configured: run \"cairn runtime init\""))
	}
	if err != nil {
		return err
	}
	o, err := options(c, version)
	if err != nil {
		return err
	}
	o.Log = slog.New(slog.NewJSONHandler(os.Stderr, nil))
	tok, err := localToken()
	if err != nil {
		return err
	}
	// The port first: jobs start as soon as the folder is open.
	ln, err := net.Listen("tcp", c.Addr)
	if err != nil {
		return err
	}
	m, err := jobs.Open(o)
	if err != nil {
		ln.Close()
		return err
	}
	defer m.Close()
	s := &api.Server{Jobs: m, Models: o.Models, Caps: api.NewCapabilities(o),
		Clients: append([]api.Client{{Name: "local", TokenSHA256: api.HashToken(tok), Workspaces: []string{"*"}}}, c.Clients...)}
	h := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, WriteTimeout: time.Minute, IdleTimeout: 2 * time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	served := make(chan error, 1)
	go func() { served <- h.Serve(ln) }()
	o.Log.Info("runtime ready", "addr", ln.Addr().String(), "version", version, "agents", len(o.Agents), "models", len(o.Models))
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = h.Shutdown(end)
	return nil // m.Close leaves the running jobs ready to go on
}

func usageJob() error {
	return errors.New(i18n.T(`usage :
  cairn job submit FICHIER|- [--wait]   soumet une demande JSON
  cairn job get ID                      état et résultat
  cairn job events ID [--follow]        ce qu'il a fait, étape par étape
  cairn job cancel ID                   demande son arrêt
  cairn job list [--state ÉTAT]         les derniers jobs
  cairn job capabilities                ce que le runtime sait faire`,
		`usage:
  cairn job submit FILE|- [--wait]      submits a JSON request
  cairn job get ID                      state and result
  cairn job events ID [--follow]        what it did, step by step
  cairn job cancel ID                   asks it to stop
  cairn job list [--state STATE]        the latest jobs
  cairn job capabilities                what the runtime can do`))
}

type client struct{ base, token string }

func (c client) do(method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequest(method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("le runtime ne répond pas (« cairn runtime serve ») : %w", "the runtime does not answer (\"cairn runtime serve\"): %w"), err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		var e struct{ Error jobs.Problem }
		_ = json.Unmarshal(data, &e)
		return nil, fmt.Errorf("%d %s: %s", resp.StatusCode, e.Error.Code, e.Error.Message)
	}
	return data, nil
}

func show(w io.Writer, data []byte) {
	var b bytes.Buffer
	if json.Indent(&b, bytes.TrimSpace(data), "", "  ") != nil {
		b.Write(data)
	}
	fmt.Fprintln(w, b.String())
}

// Job is cairn job …: a client of the runtime like any other.
func Job(args []string) error {
	if len(args) == 0 {
		return usageJob()
	}
	fs := flag.NewFlagSet("job", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	wait := fs.Bool("wait", false, "")
	follow := fs.Bool("follow", false, "")
	state := fs.String("state", "", "")
	var pos []string
	for rest := args[1:]; len(rest) > 0; {
		if rest[0] == "-" { // stdin
			pos, rest = append(pos, "-"), rest[1:]
			continue
		}
		if err := fs.Parse(rest); err != nil {
			return usageJob()
		}
		if rest = fs.Args(); len(rest) > 0 && rest[0] != "-" {
			pos, rest = append(pos, rest[0]), rest[1:]
		}
	}
	want := map[string]int{"submit": 1, "get": 1, "events": 1, "cancel": 1, "list": 0, "capabilities": 0}
	if n, ok := want[args[0]]; !ok || n != len(pos) {
		return usageJob()
	}
	conf, err := load()
	if err != nil {
		return err
	}
	tok, err := os.ReadFile(tokenFile())
	if err != nil {
		return fmt.Errorf(i18n.T("le runtime n'a jamais démarré ici (« cairn runtime serve ») : %w", "the runtime never started here (\"cairn runtime serve\"): %w"), err)
	}
	c := client{"http://" + conf.Addr, strings.TrimSpace(string(tok))}
	path := ""
	if len(pos) > 0 {
		path = "/v1/jobs/" + url.PathEscape(pos[0])
	}
	var data []byte
	switch args[0] {
	case "submit":
		var body []byte
		if pos[0] == "-" {
			body, err = io.ReadAll(os.Stdin)
		} else {
			body, err = os.ReadFile(pos[0])
		}
		if err != nil {
			return err
		}
		if data, err = c.do(http.MethodPost, "/v1/jobs", body); err != nil {
			return err
		}
		if *wait {
			var r struct {
				ID string `json:"job_id"`
			}
			if err := json.Unmarshal(data, &r); err != nil {
				return err
			}
			return c.wait(r.ID)
		}
	case "get":
		data, err = c.do(http.MethodGet, path, nil)
	case "cancel":
		data, err = c.do(http.MethodPost, path+"/cancel", nil)
	case "events":
		return c.events(path, *follow)
	case "list":
		data, err = c.do(http.MethodGet, "/v1/jobs?state="+url.QueryEscape(*state), nil)
	case "capabilities":
		data, err = c.do(http.MethodGet, "/v1/capabilities", nil)
	}
	if err != nil {
		return err
	}
	show(os.Stdout, data)
	return nil
}

const pollEvery = 500 * time.Millisecond

// wait shows the job once it is over; anything but a success is an error.
func (c client) wait(id string) error {
	fmt.Fprintln(os.Stderr, id)
	for {
		data, err := c.do(http.MethodGet, "/v1/jobs/"+id, nil)
		if err != nil {
			return err
		}
		var r api.Result
		if err := json.Unmarshal(data, &r); err != nil {
			return err
		}
		if r.State.Terminal() {
			show(os.Stdout, data)
			if r.State != jobs.Succeeded {
				return fmt.Errorf("job %s", r.State)
			}
			return nil
		}
		time.Sleep(pollEvery)
	}
}

// events prints one JSON event per line, until the job is over with follow.
func (c client) events(path string, follow bool) error {
	after := 0
	for {
		data, err := c.do(http.MethodGet, fmt.Sprintf("%s/events?after=%d", path, after), nil)
		if err != nil {
			return err
		}
		var r struct{ Events []api.Event }
		if err := json.Unmarshal(data, &r); err != nil {
			return err
		}
		over := false
		for _, e := range r.Events {
			line, _ := json.Marshal(e)
			fmt.Println(string(line))
			after = e.Seq
			switch e.Type {
			case jobs.JobSucceeded, jobs.JobFailed, jobs.JobCancelled, jobs.JobExpired:
				over = true
			}
		}
		if !follow || over {
			return nil
		}
		time.Sleep(pollEvery)
	}
}
