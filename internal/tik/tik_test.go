package tik_test

import (
	"testing"

	tikgo "github.com/romshark/tik/tik-go"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/toki/internal/tik"
	"github.com/stretchr/testify/require"
)

func TestProducesCompleteICU(t *testing.T) {
	p := tikgo.NewParser()
	f := func(t *testing.T, expect bool, tag, input string) {
		t.Helper()
		err := p.ParseFn(input, func(tk tikgo.TIK) {
			require.Equal(t, expect, tik.ProducesCompleteICU(locale.MustParse(tag), tk))
		})
		require.NoError(t, err.Err)
	}

	f(t, true, "en", "This produces a complete ICU message")
	f(t, true, "uk", "Це створює повне повідомлення")
	f(t, true, "ko", "이렇게 하면 완전한 메시지가 생성됩니다.")
	f(t, true, "ja", "これにより完全なICUメッセージが生成される")
	f(t, true, "en", `
		Neither of these placeholders require explicit translation:
		{text} {number} {integer} {date-full} {date-long} {date-medium} {date-short}
		{time-full} {time-long} {time-medium} {time-short} {currency}
	`)
	f(t, true, "uk", `
		Жоден із цих заповнювачів не потребує явного перекладу:
		{text} {number} {integer} {date-full} {date-long} {date-medium} {date-short}
		{time-full} {time-long} {time-medium} {time-short} {currency}
	`)
	f(t, true, "ja", `
		これらのプレースホルダーはどちらも明示的な翻訳を必要としません:
		{text} {number} {integer} {date-full} {date-long} {date-medium} {date-short}
		{time-full} {time-long} {time-medium} {time-short} {currency}
	`)
	f(t, true, "ko", `
		다음 플레이스홀더 중 어느 것도 명시적인 번역이 필요하지 않습니다.
		{text} {number} {integer} {date-full} {date-long} {date-medium} {date-short}
		{time-full} {time-long} {time-medium} {time-short} {currency}
	`)

	// Cardinal plural.
	f(t, true, "ja", "{name} - {# 件のメッセージ}")
	f(t, true, "ko", "{name} - {# 개의 메시지}")
	f(t, false, "en", "{name} - {# messages}")
	f(t, false, "de", "{name} - {# Nachrichten}")
	f(t, false, "uk", "{name} - {# повідомлення}")

	// Ordinal, whose gender and case the TIK doesn't give.
	f(t, false, "ja", "{name}は{ordinal}だ")
	f(t, false, "ko", "{name}은(는) {ordinal}이다.")
	f(t, false, "en", "{name} is {ordinal}")
	f(t, false, "de", "{name} ist {ordinal}")
	f(t, false, "uk", "{name} - {ordinal}")
}

func TestUpgradeCurrency(t *testing.T) {
	f := func(t *testing.T, expect, icu string) {
		t.Helper()
		require.Equal(t, expect, tik.UpgradeCurrency(icu))
	}

	f(t, "{var0, number, currency}, {var1, number, currency}",
		"{var0, number, ::currency/auto}, {var1, number, ::currency/auto}")
	f(t, "{var0,number,currency }", "{var0,number,::currency/auto }")
	f(t, "{var0, number, currency}", "{var0, number, currency}")
	f(t, "{var0, number, ::currency/EUR}", "{var0, number, ::currency/EUR}")
	f(t, "Write ::currency/auto", "Write ::currency/auto")
	f(t, "", "")
}

func TestHasOldEncoding(t *testing.T) {
	expected := "{var0, ordinal} of {var1, plural, other {# files}}"
	f := func(t *testing.T, expect bool, icu string) {
		t.Helper()
		require.Equal(t, expect, tik.HasOldEncoding(icu, expected), icu)
	}

	f(t, true, "{var0, selectordinal, other {#th}} of {var1, plural, other {# files}}")
	f(t, false, expected)
	// Messages that someone completed or changed.
	f(t, false, "{var0, selectordinal, one {#st} two {#nd} few {#rd} other {#th}} of "+
		"{var1, plural, other {# files}}")
	f(t, false, "{var0, selectordinal, other {#.}} of {var1, plural, other {# files}}")
	f(t, false, "{var0, selectordinal, other {#th}} of "+
		"{var1, plural, one {# file} other {# files}}")

	expected = "{var0_gender, select, other {{var0}}} is {var1, ordinal}, " +
		"{var2, plural, other {# before {var3_gender, select, other {{var3}}}}}"
	f(t, true, "{var0} is {var1, selectordinal, other {#th}}, "+
		"{var2, plural, other {# before {var3}}}")
	f(t, false, expected)
	f(t, false, "{var0} is {var1, selectordinal, other {#th}}, "+
		"{var2, plural, one {# before {var3}} other {# before {var3}}}")
	f(t, false, "{var0} was {var1, selectordinal, other {#th}}, "+
		"{var2, plural, other {# before {var3}}}")
}
