// Package claudesettings installs and removes agent-otel's integration in a
// Claude Code settings.json: the proxy base URL and the hook commands.
//
// Edits are surgical: top-level keys keep their order and unrelated values
// keep their content (the file is re-indented); only "env" and "hooks" are
// rewritten.
package claudesettings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// BaseURLVar is the environment variable Claude Code reads for the API base.
const BaseURLVar = "ANTHROPIC_BASE_URL"

// PreviousBaseURLVar keeps a base URL that --force replaced, so uninstall can
// put it back.
const PreviousBaseURLVar = "AGENT_OTEL_PREVIOUS_ANTHROPIC_BASE_URL"

// Events are the hooks agent-otel listens to.
var Events = []string{
	"SessionStart", "SessionEnd", "UserPromptSubmit", "Stop",
	"PreToolUse", "PostToolUse", "PostToolUseFailure",
	"SubagentStart", "SubagentStop",
}

// _toolEvents take a matcher; the others ignore it.
var _toolEvents = map[string]bool{"PreToolUse": true, "PostToolUse": true, "PostToolUseFailure": true}

// ErrInvalid reports a settings file that is not a JSON object.
var ErrInvalid = errors.New("claudesettings: settings must be a JSON object")

// ErrForeignBaseURL reports an ANTHROPIC_BASE_URL already pointing elsewhere.
var ErrForeignBaseURL = errors.New("claudesettings: " + BaseURLVar + " already points elsewhere")

// Options describes what to install.
type Options struct {
	// BaseURL is the proxy URL for ANTHROPIC_BASE_URL; empty skips it.
	BaseURL string
	// HookCommand is the command each hook runs, e.g. "/usr/local/bin/agent-otel hook".
	HookCommand string
	// Force replaces a foreign ANTHROPIC_BASE_URL instead of failing.
	Force bool
}

// Install adds the integration to settings (nil or empty means a new file)
// and returns the new content with a human-readable list of changes. It is
// idempotent: installing twice changes nothing the second time.
func Install(settings []byte, opts Options) (out []byte, changes []string, err error) {
	doc, err := parse(settings)
	if err != nil {
		return nil, nil, err
	}
	if opts.BaseURL != "" {
		change, envErr := setBaseURL(doc, opts)
		if envErr != nil {
			return nil, nil, envErr
		}
		if change != "" {
			changes = append(changes, change)
		}
	}
	hookChanges, err := addHooks(doc, opts.HookCommand)
	if err != nil {
		return nil, nil, err
	}
	changes = append(changes, hookChanges...)
	out, err = doc.marshal()
	return out, changes, err
}

func setBaseURL(doc *document, opts Options) (string, error) {
	env, err := doc.object("env")
	if err != nil {
		return "", err
	}
	cur, _ := env[BaseURLVar].(string)
	switch {
	case cur == opts.BaseURL:
		return "", nil
	case cur != "" && !opts.Force:
		return "", fmt.Errorf("%w (%s); rerun with --force to route it through agent-otel, then set AGENT_OTEL_ANTHROPIC_UPSTREAM=%s", ErrForeignBaseURL, cur, cur)
	}
	if cur != "" {
		env[PreviousBaseURLVar] = cur
	}
	env[BaseURLVar] = opts.BaseURL
	doc.set("env", env)
	return fmt.Sprintf("env.%s = %s", BaseURLVar, opts.BaseURL), nil
}

func addHooks(doc *document, cmd string) ([]string, error) {
	hooks, err := doc.object("hooks")
	if err != nil {
		return nil, err
	}
	var changes []string
	for _, ev := range Events {
		groups, _ := hooks[ev].([]any)
		if hasCatchAll(groups, cmd, _toolEvents[ev]) {
			continue
		}
		group := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": cmd}}}
		if _toolEvents[ev] {
			group["matcher"] = "*"
		}
		hooks[ev] = append(groups, group)
		changes = append(changes, "hooks."+ev+" += "+cmd)
	}
	if len(changes) > 0 {
		doc.set("hooks", hooks)
	}
	return changes, nil
}

// Uninstall removes agent-otel's integration: every hook entry running
// hookCommand, whoever added it (dropping groups and events left empty), and
// ANTHROPIC_BASE_URL when it equals baseURL, restoring the value --force
// replaced. Everything else is left alone.
func Uninstall(settings []byte, baseURL, hookCommand string) (out []byte, changes []string, err error) {
	doc, err := parse(settings)
	if err != nil {
		return nil, nil, err
	}

	if change := removeBaseURL(doc, baseURL); change != "" {
		changes = append(changes, change)
	}

	hooks, err := doc.object("hooks")
	if err != nil {
		return nil, nil, err
	}
	removed := false
	for ev, v := range hooks {
		groups, ok := v.([]any)
		if !ok || !hasCommand(groups, hookCommand) {
			continue
		}
		kept := withoutCommand(groups, hookCommand) // edits groups in place
		removed = true
		changes = append(changes, "hooks."+ev+" -= "+hookCommand)
		if len(kept) == 0 {
			delete(hooks, ev)
		} else {
			hooks[ev] = kept
		}
	}
	if removed {
		doc.setOrDelete("hooks", hooks)
	}
	slices.Sort(changes)
	out, err = doc.marshal()
	return out, changes, err
}

// hasCatchAll reports whether cmd already runs for every invocation of the
// event: for tool events, only a group matching all tools counts.
// removeBaseURL drops ANTHROPIC_BASE_URL when it is ours, restoring the
// value a forced install replaced.
func removeBaseURL(doc *document, baseURL string) string {
	env, err := doc.object("env")
	if err != nil {
		return ""
	}
	if cur, _ := env[BaseURLVar].(string); cur == "" || cur != baseURL {
		return ""
	}
	delete(env, BaseURLVar)
	change := "env." + BaseURLVar + " removed"
	if prev, _ := env[PreviousBaseURLVar].(string); prev != "" {
		env[BaseURLVar] = prev
		change = "env." + BaseURLVar + " restored to " + prev
	}
	delete(env, PreviousBaseURLVar)
	doc.setOrDelete("env", env)
	return change
}

func hasCatchAll(groups []any, cmd string, toolEvent bool) bool {
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		if m, _ := gm["matcher"].(string); toolEvent && m != "" && m != "*" {
			continue
		}
		if hasCommand([]any{g}, cmd) {
			return true
		}
	}
	return false
}

func hasCommand(groups []any, cmd string) bool {
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		hs, _ := gm["hooks"].([]any)
		for _, h := range hs {
			hm, _ := h.(map[string]any)
			if c, _ := hm["command"].(string); c == cmd {
				return true
			}
		}
	}
	return false
}

// withoutCommand drops hook entries running cmd, and groups left empty.
func withoutCommand(groups []any, cmd string) []any {
	out := make([]any, 0, len(groups))
	for _, g := range groups {
		gm, ok := g.(map[string]any)
		if !ok {
			out = append(out, g)
			continue
		}
		hs, _ := gm["hooks"].([]any)
		keep := make([]any, 0, len(hs))
		for _, h := range hs {
			hm, _ := h.(map[string]any)
			if c, _ := hm["command"].(string); c != cmd {
				keep = append(keep, h)
			}
		}
		if len(keep) == 0 {
			continue
		}
		gm["hooks"] = keep
		out = append(out, gm)
	}
	return out
}

// document is a JSON object with its top-level key order and untouched
// values preserved.
type document struct {
	keys   []string
	values map[string]json.RawMessage
}

func parse(b []byte) (*document, error) {
	d := &document{values: map[string]json.RawMessage{}}
	if len(bytes.TrimSpace(b)) == 0 {
		return d, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, ErrInvalid
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		key, _ := kt.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		if _, dup := d.values[key]; !dup {
			d.keys = append(d.keys, key)
		}
		d.values[key] = raw
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data after the settings object", ErrInvalid)
	}
	return d, nil
}

// object decodes a top-level value as an object; absent means empty.
func (d *document) object(key string) (map[string]any, error) {
	raw, ok := d.values[key]
	if !ok || string(raw) == "null" {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%w: %q is not an object", ErrInvalid, key)
	}
	return m, nil
}

func (d *document) set(key string, v any) {
	b, _ := json.Marshal(v) // maps of JSON-decoded values always marshal
	if _, ok := d.values[key]; !ok {
		d.keys = append(d.keys, key)
	}
	d.values[key] = b
}

func (d *document) setOrDelete(key string, m map[string]any) {
	if len(m) > 0 {
		d.set(key, m)
		return
	}
	delete(d.values, key)
	d.keys = slices.DeleteFunc(d.keys, func(k string) bool { return k == key })
}

func (d *document) marshal() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("{")
	for i, k := range d.keys {
		if i > 0 {
			buf.WriteString(",")
		}
		kb, _ := json.Marshal(k)
		buf.Write(kb)
		buf.WriteString(":")
		buf.Write(d.values[k])
	}
	buf.WriteString("}")
	var out bytes.Buffer
	if err := json.Indent(&out, buf.Bytes(), "", "  "); err != nil {
		return nil, fmt.Errorf("claudesettings: format: %w", err)
	}
	out.WriteString("\n")
	return out.Bytes(), nil
}

// QuoteCommand renders a binary path plus "hook" as a shell command. env
// entries (NAME=value) are prepended as shell assignments, so the hook sees
// the same settings setup used.
func QuoteCommand(binary string, env ...string) string {
	var b strings.Builder
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		b.WriteString(name + "=" + ShellQuote(value) + " ")
	}
	b.WriteString(ShellQuote(binary) + " hook")
	return b.String()
}

// ShellQuote leaves strings made only of characters no shell interprets
// bare and single-quotes anything else, so a value can never be read as
// shell syntax.
func ShellQuote(s string) string {
	safe := s != ""
	for _, r := range s {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+=:,@%", r) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
