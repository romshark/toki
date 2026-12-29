package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/licenses"
)

func TestUpToDate(t *testing.T) {
	t.Chdir("../../..")
	all, err := components()
	require.NoError(t, err)
	file, err := os.ReadFile(outPath)
	require.NoError(t, err)
	have, err := licenses.Parse(string(file))
	require.NoError(t, err)

	want := make([]licenses.Component, len(all))
	for i, c := range all {
		want[i] = c.Component
	}
	// CI has no node_modules to compare the texts with.
	for i := range have {
		have[i].License, have[i].Text = "", ""
	}
	require.Equal(t, want, have, "a dependency changed: run `make licenses`")

	toki, err := os.ReadFile("LICENSE")
	require.NoError(t, err)
	tokiCopy, err := os.ReadFile(tokiPath)
	require.NoError(t, err)
	require.Equal(t, string(toki), string(tokiCopy), "run `make licenses`")
}

func TestIdentify(t *testing.T) {
	for dir, want := range map[string]string{
		"Datastar":            "MIT",
		"Fira Code":           "OFL-1.1",
		"Go standard library": "BSD-3-Clause",
		"Lucide":              "ISC, MIT", // Has icons of Feather, under MIT.
		"Unicode CLDR":        "Unicode-3.0",
	} {
		text, err := os.ReadFile("texts/" + dir + "/LICENSE")
		require.NoError(t, err)
		require.Equal(t, want, identify(string(text)), dir)
	}
	require.Empty(t, identify("All rights reserved."))
}
