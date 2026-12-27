package sshtunnel

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEndpoint(t *testing.T) {
	for endpoint, want := range map[string]string{
		"user@host": "host:22", "user@127.0.0.1:2222": "127.0.0.1:2222",
		"user@[::1]": "[::1]:22", "user@[::1]:2200": "[::1]:2200",
	} {
		c, err := Parse(endpoint, "")
		if err != nil || c.Address() != want {
			t.Errorf("invalid endpoint %s", endpoint)
		}
	}
	for _, endpoint := range []string{"@host", "user@", "user@host:", "ssh://user@host", "user@host:0", "user@bad\nhost", "user@a@b", "user@path/file"} {
		if _, err := Parse(endpoint, ""); err == nil {
			t.Error("accepted invalid SSH endpoint")
		}
	}
}

func TestStrictSSHSettings(t *testing.T) {
	for _, field := range []string{`"private_key":"do_not_emit"`, `"password":"do_not_emit"`, `"port":"do_not_emit"`, `"port":0`, `"port":65536`, `"known_hosts":"do_not_emit"`, `"insecure":true`, `"do_not_emit":true`} {
		var cfg Config
		err := json.Unmarshal([]byte(`{"user":"user","host":"jump",`+field+`}`), &cfg)
		if err == nil || strings.Contains(err.Error(), "do_not_emit") {
			t.Fatal("expected redacted SSH validation failure")
		}
	}
}
