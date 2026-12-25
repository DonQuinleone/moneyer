package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	os.WriteFile(secret, []byte("s3cret\n"), 0o600)
	t.Setenv("MONEYER_OIDC_CLIENT_SECRET_FILE", secret)
	t.Setenv("MONEYER_ACCOUNTS_LOCAL", "false")
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Get("oidc.client_secret") != "s3cret" || c.Bool("accounts.local") || c.Int("limits.bin_days") != 30 {
		t.Error("the environment or the defaults are not used")
	}
	if err := c.Set(map[string]string{"accounts.local": "true", "limits.bin_days": "7", "numista.key": "abc", "oidc.name": "Example"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Set(map[string]string{"numista.key": "", "oidc.name": ""}); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(dir); err != nil {
		t.Fatal(err)
	}
	if c.Bool("accounts.local") || c.Int("limits.bin_days") != 7 || c.Get("numista.key") != "abc" || c.Get("oidc.name") != "single sign-on" {
		t.Error("saved settings did not come back")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config", "moneyer.toml")); strings.Contains(string(b), "s3cret") {
		t.Error("a secret from the environment was written to the file")
	}
	for k, v := range map[string]string{"limits.bin_days": "-1", "oidc.issuer": "example.com", "claude.effort": "huge", "limits.photo_mb": "lots"} {
		if err := c.Set(map[string]string{k: v}); err == nil {
			t.Errorf("%s accepts %q", k, v)
		}
	}
	os.WriteFile(filepath.Join(dir, "config", "moneyer.toml"), []byte("[oidc]\nisuer='x'\n"), 0o600)
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "oidc.isuer") {
		t.Errorf("a misspelt setting gives %v", err)
	}
}
