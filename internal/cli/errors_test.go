package cli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/romshark/cldr/locale"
	"github.com/stretchr/testify/require"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/config"
	_ "github.com/romshark/toki/internal/tokibundle" // Registers the catalogs of toki.
	"github.com/romshark/toki/internal/uilang"
)

// TestErrorTextEnglish makes sure that the English text of each error that
// errorText translates is the text of the error, which the logs showed
// before the command line had translations and -json still shows.
func TestErrorTextEnglish(t *testing.T) {
	en := toki.Default()
	for _, err := range []error{
		&UnknownCommandError{Command: "nope"},
		&BundleCorruptError{Corrupt: 3},
		&LocaleMismatchError{Flag: "de", Bundle: "en", BundlePkg: "tokibundle"},
		fmt.Errorf("%w: %w", ErrInvalidCLIArgs,
			errors.New("flag provided but not defined: -x")),
		fmt.Errorf("%w: %w", ErrInvalidCLIArgs, &config.LocaleFlagError{
			Flag: "l", Value: "xx", Err: errors.New("not well-formed"),
		}),
		fmt.Errorf("%w: %w", ErrInvalidCLIArgs,
			&config.LocaleFlagError{Flag: "t", Value: "und"}),
		fmt.Errorf("%w: %w", ErrAnalyzingSource, errors.New("loading packages")),
		ErrMissingLocaleParam,
		ErrSourceErrors,
		ErrBundleIncomplete,
		ErrBundleOutdated,
		fmt.Errorf("%w: %w", ErrInvalidCLIArgs,
			&FlagConflictError{Flags: [2]string{"format", "json"}}),
		ErrGenerateBundleFirst,
		&NoCatalogError{Locale: "pt-BR"},
		&NoDomainError{Domain: "toki.cli"},
		fmt.Errorf("%w: %w", ErrInvalidCLIArgs, &ChoiceFlagError{
			Flag: "status", Value: "blank,new", Choice: "new",
			Choices: []string{"blank", "complete"},
		}),
		fmt.Errorf("%w: %w", ErrInvalidCLIArgs, &OutsideModuleError{Path: "../app"}),
		fmt.Errorf("%w: %w", ErrInvalidCLIArgs, &FlagValueError{
			Flag: "match", Value: "(", Err: errors.New("missing closing )"),
		}),
		ErrDesktopUnavailable,
	} {
		require.Equal(t, err.Error(), errorText(en, err))
	}
}

func TestErrorTextTranslates(t *testing.T) {
	de := uilang.Reader(locale.MustParse("de"))
	err := &UnknownCommandError{Command: "nope"}
	require.NotEqual(t, err.Error(), errorText(de, err))
	require.Contains(t, errorText(de, err), "nope")

	// An error of another layer stays English.
	other := errors.New("permission denied")
	require.Equal(t, other.Error(), errorText(de, other))
}
