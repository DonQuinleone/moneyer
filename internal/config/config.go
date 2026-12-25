// Package config holds the settings of the whole installation. They live in one file; an
// environment variable wins over the file, and is shown as fixed in the app.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"moneyer/internal/settings"
)

func address(v string) error {
	if u, err := url.Parse(v); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("use a full address, such as https://coins.example.com")
	}
	return nil
}

var Schema = settings.Schema{
	{Key: "server", Label: "Server", Settings: []settings.Setting{
		{Key: "server.url", Label: "Public address", Default: "http://localhost:8080", Restart: true, Check: address},
		{Key: "server.listen", Label: "Listen on", Default: "127.0.0.1:8080", Restart: true},
		{Key: "server.database", Label: "Database", Kind: settings.Secret, Restart: true},
		{Key: "server.trust_proxy", Label: "Trust the proxy's client address", Kind: settings.Bool, Default: "false"},
	}},
	{Key: "accounts", Label: "Accounts", Settings: []settings.Setting{
		{Key: "accounts.local", Label: "Sign in with a password", Kind: settings.Bool, Default: "true"},
		{Key: "accounts.session_days", Label: "Stay signed in for", Unit: "days", Kind: settings.Number, Min: 1, Max: 400, Default: "30"},
	}},
	{Key: "oidc", Label: "Single sign-on", Settings: []settings.Setting{
		{Key: "oidc.name", Label: "Name on the button", Default: "single sign-on"},
		{Key: "oidc.issuer", Label: "Issuer address", Check: address},
		{Key: "oidc.client_id", Label: "Client ID"},
		{Key: "oidc.client_secret", Label: "Client secret", Kind: settings.Secret},
		{Key: "oidc.scopes", Label: "Scopes", Default: "openid profile email"},
		{Key: "oidc.create", Label: "Create an account on first sign-in", Kind: settings.Bool, Default: "true"},
		{Key: "oidc.groups_claim", Label: "Groups claim", Default: "groups"},
		{Key: "oidc.required_group", Label: "Required group"},
		{Key: "oidc.admin_group", Label: "Administrators group"},
	}},
	{Key: "numista", Label: "Numista", Settings: []settings.Setting{
		{Key: "numista.key", Label: "API key for everyone", Kind: settings.Secret},
		{Key: "numista.address", Label: "API address", Default: "https://api.numista.com/v3", Check: address},
	}},
	{Key: "claude", Label: "Recognition", Settings: []settings.Setting{
		{Key: "claude.key", Label: "Claude API key for everyone", Kind: settings.Secret},
		{Key: "claude.monthly", Label: "Coins each person may read with it", Unit: "a month", Kind: settings.Number, Min: 0, Default: "200"},
		{Key: "claude.address", Label: "API address", Default: "https://api.anthropic.com", Check: address},
		{Key: "claude.model", Label: "Model", Default: "claude-opus-5-6"},
		{Key: "claude.effort", Label: "Effort", Kind: settings.Choice, Default: "medium", Options: []settings.Option{{Value: "low", Label: "Low"}, {Value: "medium", Label: "Medium"}, {Value: "high", Label: "High"}}},
	}},
	{Key: "limits", Label: "Limits", Settings: []settings.Setting{
		{Key: "limits.photo_mb", Label: "Largest photograph", Unit: "MB", Kind: settings.Number, Min: 1, Max: 200, Default: "25"},
		{Key: "limits.import_mb", Label: "Largest import", Unit: "MB", Kind: settings.Number, Min: 1, Default: "2048"},
		{Key: "limits.bin_days", Label: "Empty the bin after", Unit: "days", Kind: settings.Number, Min: 1, Default: "30"},
	}},
}

type Config struct {
	Data string
	file *settings.File
	env  map[string]string
}

// Env is the environment variable that fixes a setting.
func Env(key string) string { return "MONEYER_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_")) }

// Load reads the settings file in the data directory, and the environment.
func Load(data string) (*Config, error) {
	c := &Config{Data: data, env: map[string]string{}}
	for _, g := range Schema {
		for _, s := range g.Settings {
			v, ok := os.LookupEnv(Env(s.Key))
			if file := os.Getenv(Env(s.Key) + "_FILE"); file != "" {
				b, err := os.ReadFile(file)
				if err != nil {
					return nil, fmt.Errorf("%s_FILE: %w", Env(s.Key), err)
				}
				v, ok = strings.TrimSpace(string(b)), true
			}
			if !ok {
				continue
			}
			if err := s.Valid(v); err != nil {
				return nil, fmt.Errorf("%s: %w", Env(s.Key), err)
			}
			c.env[s.Key] = v
		}
	}
	c.file = settings.Open(filepath.Join(data, "config", "moneyer.toml"), Schema)
	return c, c.file.Refresh()
}

func (c *Config) Get(key string) string {
	if v, ok := c.env[key]; ok && v != "" {
		return v
	}
	c.file.Refresh()
	return c.file.Get(key)
}

func (c *Config) Bool(key string) bool  { return c.Get(key) == "true" }
func (c *Config) Int(key string) int    { n, _ := strconv.Atoi(c.Get(key)); return n }
func (c *Config) Fixed(key string) bool { _, ok := c.env[key]; return ok }

// Problem is what is wrong with the settings file, if anything.
func (c *Config) Problem() error { return c.file.Refresh() }

// Set changes settings. A secret left empty keeps its value, and fixed ones are ignored.
func (c *Config) Set(values map[string]string) error {
	change := map[string]string{}
	for k, v := range values {
		s, ok := Schema.Find(k)
		if ok && !c.Fixed(k) && (s.Kind != settings.Secret || v != "") {
			change[k] = v
		}
	}
	return c.file.Set(change)
}
