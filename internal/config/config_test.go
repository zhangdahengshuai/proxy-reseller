package config

import "testing"

func TestLoadRequiresUpstreamKey(t *testing.T) {
	t.Setenv("UPSTREAM_KEY", "")
	t.Setenv("JWT_SECRET", "12345678901234567890123456789012")
	t.Setenv("ADMIN_BIND", "127.0.0.1")
	if _, err := Load(); err == nil || err.Error() != "UPSTREAM_KEY is required" {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadAcceptsCompleteRequiredConfig(t *testing.T) {
	t.Setenv("UPSTREAM_KEY", "secret")
	t.Setenv("JWT_SECRET", "12345678901234567890123456789012")
	t.Setenv("ADMIN_BIND", "127.0.0.1")
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
}
