package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigKeys(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ key, alias, value, want, unset string }{
		{"defaultRoom", "default_room", " Kitchen ", "Kitchen", ""},
		{"defaultTimeout", "default_timeout", "15000ms", "15s", ""},
		{"format", "format", "JSON", "json", "plain"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			out := h.must(t, "config", "set", tc.alias, tc.value, "--format", "json")
			if !strings.Contains(out, `"key": "`+tc.alias+`"`) || !strings.Contains(out, `"value": "`+tc.value+`"`) {
				t.Fatal(out)
			}
			if got := h.must(t, "config", "get", tc.key, "--format", "plain"); got != tc.key+"="+tc.want+"\n" {
				t.Fatal(got)
			}
			if got := h.must(t, "config", "get", tc.alias, "--format", "json"); !strings.Contains(got, `"`+tc.alias+`": "`+tc.want+`"`) {
				t.Fatal(got)
			}
			h.must(t, "config", "unset", tc.alias)
			if got := h.must(t, "config", "get", tc.key); got != tc.key+"="+tc.unset+"\n" {
				t.Fatal(got)
			}
		})
	}
}

func TestConfigPathAndDefaults(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	path := filepath.Join(h.configDir, "config.json")
	if got := h.must(t, "config", "path"); got != path+"\n" {
		t.Fatal(got)
	}
	if got := h.must(t, "config", "path", "--format", "json"); !strings.Contains(got, `"path": "`+path+`"`) {
		t.Fatal(got)
	}
	if got := h.must(t, "config", "get"); got != "defaultRoom=\ndefaultTimeout=\nformat=plain\n" {
		t.Fatal(got)
	}
	if got := h.must(t, "config", "get", "--format", "json"); got != "{\n  \"format\": \"plain\"\n}\n" {
		t.Fatal(got)
	}
	h.fails(t, "invalid format", "config", "set", "format", "banana")
	h.fails(t, "invalid defaultTimeout", "config", "set", "default_timeout", "0s")
	h.fails(t, "unknown key: room", "config", "get", "room")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.fails(t, path, "status")
}
