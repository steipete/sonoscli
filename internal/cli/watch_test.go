package cli

import "testing"

func TestLocalIPForRemote_Localhost(t *testing.T) {
	t.Parallel()
	ip, err := localIPForRemote(t.Context(), "127.0.0.1:1900")
	if err != nil {
		t.Fatalf("localIPForRemote: %v", err)
	}
	if ip != "127.0.0.1" {
		t.Fatalf("unexpected ip: %q", ip)
	}
}
