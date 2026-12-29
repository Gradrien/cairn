// Package runtimecmd is cairn's command line for the runtime: starting it
// (cairn runtime …) and using it as any client does (cairn job …).
package runtimecmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cairn/internal/agent"
	"cairn/internal/api"
	"cairn/internal/config"
	"cairn/internal/jobs"
	"cairn/internal/model"
	"cairn/internal/tool"
)

// Config is ~/.cairn/runtime/config.json. It is apart from cairn's own: the
// runtime needs no project, no multiplexer and no screen.
type Config struct {
	Addr string `json:"addr"`
	// BehindTLS says a proxy adds TLS in front: without it the runtime only
	// listens to this machine.
	BehindTLS     bool                    `json:"behind_tls_proxy,omitempty"`
	Workers       int                     `json:"workers"`
	MaxQueued     int                     `json:"max_queued"`
	JobTTLHours   int                     `json:"job_ttl_hours"`
	MaxAttempts   int                     `json:"max_attempts"`
	MaxTokens     int64                   `json:"max_tokens"`
	MaxRuntimeSec int64                   `json:"max_runtime_sec"`
	MaxToolCalls  int                     `json:"max_tool_calls"`
	Models        map[string]model.Config `json:"models"`
	Clients       []api.Client            `json:"clients"`
}

func defaults() Config {
	return Config{Addr: "127.0.0.1:7717", Workers: 2, MaxQueued: 100, JobTTLHours: 24, MaxAttempts: 3,
		MaxTokens: 200_000, MaxRuntimeSec: 1800, MaxToolCalls: 50,
		Models: map[string]model.Config{}, Clients: []api.Client{}}
}

// dir holds what the runtime writes: jobs, lock, local token.
func dir() string { return filepath.Join(config.Dir(), "runtime") }

// confDir holds what it is given: config.json, agents/ and contracts/. A
// server ships them with its image, read-only and apart from the data; they
// hold no secret.
func confDir() string {
	if d := os.Getenv("CAIRN_RUNTIME_CONFIG"); d != "" {
		return d
	}
	return dir()
}

func file() string      { return filepath.Join(confDir(), "config.json") }
func tokenFile() string { return filepath.Join(dir(), "local.token") }

func load() (Config, error) {
	c := defaults()
	f, err := os.Open(file())
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", file(), err)
	}
	host, _, err := net.SplitHostPort(c.Addr)
	if err != nil {
		return c, fmt.Errorf("%s: addr: %w", file(), err)
	}
	if !model.Loopback(host) && !c.BehindTLS {
		return c, fmt.Errorf("%s: %s is open to the network and the runtime speaks plain HTTP: put a TLS proxy in front and set \"behind_tls_proxy\": true", file(), c.Addr)
	}
	names := map[string]bool{"local": true}
	for _, cl := range c.Clients {
		if names[cl.Name] || !agent.Name.MatchString(cl.Name) || len(cl.TokenSHA256) != 64 || len(cl.Workspaces) == 0 {
			return c, fmt.Errorf("%s: client %q: a unique name, a token_sha256 and workspaces are needed", file(), cl.Name)
		}
		names[cl.Name] = true
	}
	return c, nil
}

func save(c Config) error {
	if err := os.MkdirAll(confDir(), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := file() + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file())
}

// options builds the runtime from the config, agents/*.md and contracts/*.json.
// Everything is checked here, before the first job.
func options(c Config, version string) (jobs.Options, error) {
	o := jobs.Options{Dir: dir(), Version: version, Workers: c.Workers, MaxQueued: c.MaxQueued,
		TTL: time.Duration(c.JobTTLHours) * time.Hour, Attempts: c.MaxAttempts, Backoff: 2 * time.Second,
		Limits:    agent.Limits{MaxTokens: c.MaxTokens, MaxRuntimeSec: c.MaxRuntimeSec, MaxToolCalls: c.MaxToolCalls},
		Agents:    map[string]agent.Definition{},
		Contracts: map[string]agent.Contract{},
		Models:    map[string]jobs.ModelEntry{},
		Tools:     tool.Builtin()}
	for name, mc := range c.Models {
		m, err := model.New(mc)
		if err != nil {
			return o, fmt.Errorf("model %s: %w", name, err)
		}
		if p := mc.Price; p != nil && (p.Input < 0 || p.Output < 0) {
			return o, fmt.Errorf("model %s: negative price", name)
		}
		o.Models[name] = jobs.ModelEntry{Model: m, Price: mc.Price}
	}
	err := each("agents", ".md", func(name string, data []byte) error {
		d, err := agent.ParseDefinition(name, string(data))
		if err != nil {
			return err
		}
		if o.Models[d.Model].Model == nil {
			return fmt.Errorf("agent %s: model %q is not in %s", name, d.Model, file())
		}
		for _, t := range d.Tools {
			if o.Tools[t] == nil {
				return fmt.Errorf("agent %s: no tool %q", name, t)
			}
		}
		o.Agents[name] = d
		return nil
	})
	if err != nil {
		return o, err
	}
	return o, each("contracts", ".json", func(name string, data []byte) error {
		k := agent.Contract{}
		if err := json.Unmarshal(data, &k); err != nil {
			return fmt.Errorf("contract %s: %w", name, err)
		}
		k.Name = name
		if err := k.Compile(); err != nil {
			return err
		}
		o.Contracts[name] = k
		return nil
	})
}

func each(sub, ext string, f func(name string, data []byte) error) error {
	es, err := os.ReadDir(filepath.Join(confDir(), sub))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range es {
		name, ok := strings.CutSuffix(e.Name(), ext)
		if !ok || strings.HasPrefix(name, ".") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(confDir(), sub, e.Name()))
		if err != nil {
			return err
		}
		if err := f(name, data); err != nil {
			return err
		}
	}
	return nil
}
