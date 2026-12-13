package termcolor

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnabled(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	require.NoError(t, err)
	defer func() { _ = file.Close() }()

	for _, tt := range []struct {
		name   string
		env    []string
		expect bool
	}{
		{"not a terminal", nil, false},
		{"forced", []string{"FORCE_COLOR=1"}, true},
		{"forced with any value", []string{"FORCE_COLOR=0"}, true},
		{"forced on a dumb terminal", []string{"TERM=dumb", "FORCE_COLOR=1"}, true},
		{"NO_COLOR wins", []string{"FORCE_COLOR=1", "NO_COLOR=1"}, false},
		{"empty NO_COLOR", []string{"FORCE_COLOR=1", "NO_COLOR="}, true},
		{"last setting counts", []string{"FORCE_COLOR=1", "FORCE_COLOR="}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expect, Enabled(tt.env, new(bytes.Buffer)))
			require.Equal(t, tt.expect, Enabled(tt.env, file))
		})
	}
}
