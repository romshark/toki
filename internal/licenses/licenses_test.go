package licenses_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/licenses"
)

func TestParse(t *testing.T) {
	want := []licenses.Component{
		{
			Name: "Fira Code", Version: "v6.002", Type: licenses.TypeAsset,
			License: "OFL-1.1", Text: "Copyright: someone\n\nPERMISSION\n=====",
		},
		{
			Name: licenses.GoStandardLibrary, Type: licenses.TypeGo,
			License: "BSD-3-Clause, MIT", Text: "  Indented",
		},
	}
	have, err := licenses.Parse(licenses.Format(want))
	require.NoError(t, err)
	require.Equal(t, want, have)
}

func TestParseError(t *testing.T) {
	file := licenses.Format([]licenses.Component{{Name: "a", Type: licenses.TypeGo}})
	_, err := licenses.Parse(file + file[len(file)-90:])
	require.Error(t, err)
}
