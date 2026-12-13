package log

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSetWriterColor(t *testing.T) {
	for _, tt := range []struct {
		name   string
		env    []string
		expect bool
	}{
		{"not a terminal", nil, false},
		{"forced", []string{"FORCE_COLOR=1"}, true},
		{"NO_COLOR wins", []string{"FORCE_COLOR=1", "NO_COLOR=1"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			SetWriter(&b, tt.env, false)
			Info("saved", "file", "a.arb")
			require.Contains(t, b.String(), "saved")
			require.Equal(t, tt.expect, bytes.Contains(b.Bytes(), []byte("\x1b[")))
		})
	}
}
