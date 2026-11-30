// Package config loads the static, startup-time configuration.
//
// Feature flags are deliberately dumb: they are read once at startup from the
// environment and never change at runtime. Changing a flag means a redeploy.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
)

// ErrInvalid reports a configuration that parsed but is not usable.
var ErrInvalid = errors.New("config: invalid")

// LookupFunc resolves an environment variable. os.LookupEnv satisfies it.
type LookupFunc func(key string) (string, bool)

// FieldError reports a single environment variable that failed to parse.
type FieldError struct {
	Key string
	Err error
}

func (e *FieldError) Error() string {
	return "config: " + e.Key + ": " + e.Err.Error()
}

func (e *FieldError) Unwrap() error {
	return e.Err
}

// Features toggles whole subsystems. Each flag maps to one env variable.
type Features struct {
	// Proxy enables the LLM API reverse proxy ingestor.
	Proxy bool
	// Hooks enables the harness hook event ingestor.
	Hooks bool
	// ContentCapture exports prompts and tool I/O as logs.
	ContentCapture bool
	// PartialSpans periodically flushes long-running spans as partial spans.
	PartialSpans bool
}

// Config is the full sidecar configuration.
type Config struct {
	ListenAddr   string
	OTLPEndpoint string
	// AnthropicUpstream is where the proxy forwards Anthropic API traffic.
	AnthropicUpstream string
	// HookEndpoint is the sidecar base URL the hook client posts to.
	HookEndpoint string
	// HookTimeout bounds one hook client call, on the agent's hot path.
	HookTimeout         time.Duration
	LogLevel            slog.Level
	PartialSpanInterval time.Duration
	ShutdownTimeout     time.Duration
	Features            Features
}

// Default returns the configuration used when no variables are set.
func Default() Config {
	return Config{
		ListenAddr:          "127.0.0.1:4820",
		OTLPEndpoint:        "http://localhost:4318",
		AnthropicUpstream:   "https://api.anthropic.com",
		HookEndpoint:        "http://127.0.0.1:4820",
		HookTimeout:         100 * time.Millisecond,
		LogLevel:            slog.LevelInfo,
		PartialSpanInterval: 5 * time.Minute,
		ShutdownTimeout:     10 * time.Second,
		Features: Features{
			Proxy:          true,
			Hooks:          true,
			ContentCapture: false,
			PartialSpans:   true,
		},
	}
}

// Load builds a Config from Default overridden by prefixed environment
// variables (see buildinfo.EnvPrefix), then validates it.
func Load(lookup LookupFunc) (Config, error) {
	cfg := Default()
	l := loader{lookup: lookup, prefix: buildinfo.EnvPrefix()}

	l.str("LISTEN_ADDR", &cfg.ListenAddr)
	l.str("OTLP_ENDPOINT", &cfg.OTLPEndpoint)
	l.str("ANTHROPIC_UPSTREAM", &cfg.AnthropicUpstream)
	l.level("LOG_LEVEL", &cfg.LogLevel)
	l.str("HOOK_ENDPOINT", &cfg.HookEndpoint)
	l.duration("HOOK_TIMEOUT", &cfg.HookTimeout)
	l.duration("PARTIAL_SPAN_INTERVAL", &cfg.PartialSpanInterval)
	l.duration("SHUTDOWN_TIMEOUT", &cfg.ShutdownTimeout)
	l.boolean("FEATURE_PROXY", &cfg.Features.Proxy)
	l.boolean("FEATURE_HOOKS", &cfg.Features.Hooks)
	l.boolean("FEATURE_CONTENT_CAPTURE", &cfg.Features.ContentCapture)
	l.boolean("FEATURE_PARTIAL_SPANS", &cfg.Features.PartialSpans)

	if err := errors.Join(l.errs...); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks cross-field invariants.
func (c Config) Validate() error {
	var errs []error
	if c.ListenAddr == "" {
		errs = append(errs, fmt.Errorf("%w: listen address is empty", ErrInvalid))
	}
	if _, err := ParseHTTPURL("OTLP endpoint", c.OTLPEndpoint); err != nil {
		errs = append(errs, err)
	}
	if c.Features.Proxy {
		if _, err := ParseHTTPURL("anthropic upstream", c.AnthropicUpstream); err != nil {
			errs = append(errs, err)
		}
	}
	if _, err := ParseHTTPURL("hook endpoint", c.HookEndpoint); err != nil {
		errs = append(errs, err)
	}
	if c.HookTimeout <= 0 {
		errs = append(errs, fmt.Errorf("%w: hook timeout must be positive", ErrInvalid))
	}
	if c.ShutdownTimeout <= 0 {
		errs = append(errs, fmt.Errorf("%w: shutdown timeout must be positive", ErrInvalid))
	}
	if c.Features.PartialSpans && c.PartialSpanInterval <= 0 {
		errs = append(errs, fmt.Errorf("%w: partial span interval must be positive", ErrInvalid))
	}
	return errors.Join(errs...)
}

// ParseHTTPURL parses and checks an absolute http(s) URL; what names it in
// errors.
func ParseHTTPURL(what, raw string) (*url.URL, error) {
	// Errors never echo raw: it may embed credentials (user:pass@host).
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not a valid URL", ErrInvalid, what)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%w: %s %q must be an absolute http(s) URL",
			ErrInvalid, what, u.Redacted())
	}
	return u, nil
}

type loader struct {
	lookup LookupFunc
	prefix string
	errs   []error
}

func (l *loader) str(key string, dst *string) {
	if v, ok := l.lookup(l.prefix + key); ok {
		*dst = v
	}
}

func (l *loader) boolean(key string, dst *bool) {
	v, ok := l.lookup(l.prefix + key)
	if !ok {
		return
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		l.errs = append(l.errs, &FieldError{Key: l.prefix + key, Err: err})
		return
	}
	*dst = b
}

func (l *loader) level(key string, dst *slog.Level) {
	v, ok := l.lookup(l.prefix + key)
	if !ok {
		return
	}
	if err := dst.UnmarshalText([]byte(v)); err != nil {
		l.errs = append(l.errs, &FieldError{Key: l.prefix + key, Err: err})
	}
}

func (l *loader) duration(key string, dst *time.Duration) {
	v, ok := l.lookup(l.prefix + key)
	if !ok {
		return
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		l.errs = append(l.errs, &FieldError{Key: l.prefix + key, Err: err})
		return
	}
	*dst = d
}
