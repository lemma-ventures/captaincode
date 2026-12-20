package captaincode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Kiro exposes the effort menu for the selected model over ACP. Switching
// models in this discovery session costs no inference and does not alter a
// worker's settings. The worker later gets an explicit --model and --effort.
func highestKiro(ctx context.Context, dir string) (ModelTarget, error) {
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return ModelTarget{}, err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := catalogCommand(ctx, dir, ergoBin(), "acp", "--agent-engine", "v3", "--auth-method", "cli")
	in, err := cmd.StdinPipe()
	if err != nil {
		return ModelTarget{}, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return ModelTarget{}, err
	}
	if err = cmd.Start(); err != nil {
		return ModelTarget{}, err
	}
	defer func() { in.Close(); cancel(); _ = cmd.Wait() }()
	conn := kiroCatalogRPC{enc: json.NewEncoder(in), dec: json.NewDecoder(out)}
	if err = conn.call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}, nil); err != nil {
		return ModelTarget{}, fmt.Errorf("cannot initialize the Kiro account picker (check kiro-cli login): %w", err)
	}
	var session struct {
		SessionID     string
		ConfigOptions []kiroPicker
	}
	if err = conn.call("session/new", map[string]any{"cwd": dir, "mcpServers": []any{}}, &session); err != nil {
		if ergoCLIAuthError(err.Error()) || strings.Contains(strings.ToLower(err.Error()), "authenticat") {
			return ModelTarget{}, loginNeeded(LegErgo, "kiro-cli login", "the model picker requires authentication")
		}
		return ModelTarget{}, fmt.Errorf("cannot read Kiro's account model picker (check kiro-cli login): %w", err)
	}
	best := ""
	var current string
	for _, o := range session.ConfigOptions {
		if o.ID != "model" {
			continue
		}
		current = o.CurrentValue
		for _, id := range o.values() {
			if strongerCLIModel(strings.ToLower(id), strings.ToLower(best), []string{"fable", "astra", "opus", "ergo", "grok", "sonnet", "sol", "kimi", "deepseek", "haiku", "luna"}) {
				best = id
			}
		}
	}
	if best == "" || session.SessionID == "" {
		return ModelTarget{}, errors.New("no ranked model in the Kiro account picker")
	}
	if current != best {
		var result struct{ ConfigOptions []kiroPicker }
		err = conn.call("session/set_config_option", map[string]string{"sessionId": session.SessionID, "configId": "model", "value": best}, &result)
		if err != nil {
			return ModelTarget{}, err
		}
		session.ConfigOptions = result.ConfigOptions
	}
	for _, o := range session.ConfigOptions {
		if o.ID == "effortLevel" {
			if effort := topEffort(o.values()); effort != "" {
				return ModelTarget{best, effort}, nil
			}
		}
	}
	return ModelTarget{}, fmt.Errorf("Kiro did not advertise reasoning levels for %s", best)
}

type kiroOption struct {
	Value   string
	Options []kiroOption
}
type kiroPicker struct {
	ID, CurrentValue string
	Options          []kiroOption
}

func (o kiroPicker) values() []string {
	var values []string
	for _, option := range o.Options {
		if option.Value != "" {
			values = append(values, option.Value)
		}
		for _, child := range option.Options {
			if child.Value != "" {
				values = append(values, child.Value)
			}
		}
	}
	return values
}

type kiroCatalogRPC struct {
	enc *json.Encoder
	dec *json.Decoder
	id  int
}

func (c *kiroCatalogRPC) call(method string, params any, result any) error {
	c.id++
	if err := c.enc.Encode(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		var r struct {
			ID     json.RawMessage
			Method string
			Error  *struct {
				Code    int
				Message string
			}
			Result json.RawMessage
		}
		if err := c.dec.Decode(&r); err != nil {
			return fmt.Errorf("Kiro %s: %w", method, err)
		}
		if r.Method != "" {
			if len(r.ID) > 0 {
				if err := c.enc.Encode(map[string]any{"jsonrpc": "2.0", "id": r.ID, "error": map[string]any{"code": -32601, "message": "not supported by the model picker"}}); err != nil {
					return err
				}
			}
			continue
		}
		if string(r.ID) != fmt.Sprint(c.id) {
			continue
		}
		if r.Error != nil {
			return fmt.Errorf("Kiro %s: %s", method, r.Error.Message)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(r.Result, result)
	}
}
