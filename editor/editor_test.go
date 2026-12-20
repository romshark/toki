package editor

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAllowedHost(t *testing.T) {
	for _, tt := range []struct {
		host, listenHost string
		want             bool
	}{
		{"127.0.0.1:52417", "127.0.0.1", true},
		{"127.0.0.1", "127.0.0.1", true},
		{"[::1]:8080", "", true},
		{"[::1]", "", true},
		{"192.168.1.5:8080", "0.0.0.0", true},
		{"localhost:8080", "127.0.0.1", true},
		{"LOCALHOST.:8080", "127.0.0.1", true},
		{"app.localhost:8080", "127.0.0.1", true},
		{"devbox.lan:8080", "devbox.lan", true},
		{"DevBox.lan:8080", "devbox.lan", true},

		// Names an attacker could rebind.
		{"evil.example:8080", "127.0.0.1", false},
		{"evil.example:8080", "", false},
		{"localhost.evil.example:8080", "localhost", false},
		{"evil.example:8080", "devbox.lan", false},
		{"", "", false},
	} {
		require.Equal(t, tt.want, allowedHost(tt.host, tt.listenHost),
			"host %q, listen host %q", tt.host, tt.listenHost)
	}
}
