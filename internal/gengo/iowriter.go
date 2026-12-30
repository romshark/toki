package gengo

import (
	"fmt"
	"strconv"

	"github.com/romshark/icumsg"
)

// writeFunc writes a translation function as a map entry.
func (w *Writer) writeFunc(id, icuMsg string, tokens []icumsg.Token) {
	w.m = icuMsg
	w.t = tokens
	w.i = 0

	w.line("%s: func(w io.Writer, args ...any) (written int, err error) {", id)
	w.depth++
	endIndex := len(w.t)
	if s := w.literalConcat(endIndex); s != "" {
		w.line("return wrs(w, %q)", unescapeICULiteral(s))
	} else if endIndex == 0 {
		// No tokens but non-empty message. Write raw ICU as literal.
		w.line("return wrs(w, %q)", icuMsg)
	} else {
		w.line("var n int")
		w.writeExpr(endIndex)
		w.line("return written, nil")
	}
	w.depth--
	w.line("},")
}

// writeCount writes the check of err and the count of n after a write.
func (w *Writer) writeCount() {
	w.line("if err != nil {")
	w.line("\treturn written, err")
	w.line("}")
	w.line("written += n")
}

func (w *Writer) writeExpr(endIndex int) {
	if s := w.literalConcat(endIndex); s != "" {
		w.line("_ = args")
		w.line("n, err = wrs(w, %q)", unescapeICULiteral(s))
		w.writeCount()
		return
	}

	for w.i < endIndex {
		t := w.t[w.i]
		switch t.Type {
		case icumsg.TokenTypeLiteral:
			w.line("n, err = wrs(w, %q)", unescapeICULiteral(t.String(w.m, w.t)))
			w.writeCount()
			w.i++ // Advance.
		case icumsg.TokenTypeSimpleArg:
			w.writeSimpleArg()
		case icumsg.TokenTypePlural:
			w.writePlural(false)
		case icumsg.TokenTypeSelectOrdinal:
			w.writePlural(true)
		case icumsg.TokenTypeSelect:
			w.writeSelect()
		default:
			// This should never happen since writeExpr is always
			// called on the above mentioned token types.
			panic(t.Type.String())
		}
	}
}

func (w *Writer) writeSimpleArg() {
	argNameToken := w.t[w.i+1].String(w.m, w.t)
	arg, err := parseArgName(argNameToken)
	if err != nil {
		// This should never happen because argument names are checked
		// before the Go bundle code is generated.
		panic(err)
	}
	if w.i+2 >= len(w.t) || !isTokenArgType(w.t[w.i+2].Type) {
		// No argument type.
		w.line("{")
		w.line("\ts, _ := sv(args[%d])", arg.Index)
		w.line("\tn, err = wrs(w, s)")
		w.line("}")
		w.writeCount()
		w.i += 2
		return
	}

	switch w.t[w.i+2].Type {
	case icumsg.TokenTypeArgTypeNumber:
		if w.i+3 < len(w.t) && isTokenArgStyle(w.t[w.i+3].Type) {
			switch tp := w.t[w.i+3].Type; tp {
			case icumsg.TokenTypeArgStyleCurrency:
				w.line("{")
				w.depth++
				w.line("c := args[%d].(toki.Currency)", arg.Index)
				w.line("s, _ := number.Currency(%s, c.Type).Format(c.Amount)",
					w.localeVar())
				w.line("n, err = wrs(w, s)")
				w.writeCount()
				w.depth--
				w.line("}")
			case icumsg.TokenTypeArgStyleInteger:
				// ICU writes the number rounded to an integer.
				w.line("n, err = writeNumber(w, %s.WithFractionDigits(0, 0), args[%d])",
					w.decimalVar(), arg.Index)
				w.writeCount()
			default:
				panic(fmt.Errorf("unsupported number style: %q", tp.String()))
			}
			w.i += 4
			return
		}
		w.line("n, err = writeNumber(w, %s, args[%d])", w.decimalVar(), arg.Index)
		w.writeCount()
		w.i += 3
		return
	case icumsg.TokenTypeArgTypeOrdinal:
		w.line("n, err = writeOrdinal(w, ordinal.New(%s), args[%d])",
			w.localeVar(), arg.Index)
		w.writeCount()
		w.i += 3
		return
	case icumsg.TokenTypeArgTypeDate:
		w.writeArgDateTime(arg.Index, "Date")
		return
	case icumsg.TokenTypeArgTypeTime:
		w.writeArgDateTime(arg.Index, "Time")
		return
	}

	tokStyle := w.t[w.i+3]
	if !isTokenArgStyle(tokStyle.Type) {
		// Argument type only.
		w.i += 3
		w.line("n, err = wrs(w, args[%d].(string))", arg.Index)
		w.writeCount()
		return
	}
	// This should never happen
	panic(tokStyle.Type.String())
}

// writeArgDateTime writes a date or time argument in the format that format,
// Date or Time of package datetime, returns for its style.
func (w *Writer) writeArgDateTime(argIndex int, format string) {
	tokStyle := w.t[w.i+3]
	w.i += 4
	var length string
	switch tokStyle.Type {
	case icumsg.TokenTypeArgStyleFull:
		length = "Full"
	case icumsg.TokenTypeArgStyleLong:
		length = "Long"
	case icumsg.TokenTypeArgStyleMedium:
		length = "Medium"
	case icumsg.TokenTypeArgStyleShort:
		length = "Short"
	default:
		// This should never happen because this switch is exhaustive.
		panic(tokStyle.Type.String())
	}
	w.line("n, err = wrs(w, datetime.%s(%s, datetime.%s).Format(args[%d].(time.Time)))",
		format, w.localeVar(), length, argIndex)
	w.writeCount()
}

func (w *Writer) writePlural(ordinal bool) {
	t := w.t[w.i]
	argNameToken := w.t[w.i+1].String(w.m, w.t)
	argIndex, err := parseArgName(argNameToken)
	if err != nil {
		panic(err)
	}

	offset := uint64(0)
	if ot := w.t[w.i+2]; ot.Type == icumsg.TokenTypePluralOffset {
		// Has offset parameter.
		s := ot.String(w.m, w.t)
		if offset, err = strconv.ParseUint(s, 10, 64); err != nil {
			// This should never happen because the offset number
			// is validated when the ICU message is parsed.
			panic(err)
		}
	}

	rule := w.cardinalVar()
	if ordinal {
		rule = w.ordinalVar()
	}
	// The plural rule and # take the argument minus the offset.
	number := fmt.Sprintf("args[%d]", argIndex.Index)
	if offset != 0 {
		number = fmt.Sprintf("subtract(args[%d], %d)", argIndex.Index, offset)
	}

	// Exact =n options match the argument before the offset is subtracted
	// and take precedence over the plural rule.
	hasExact := false
	var iOther, iZero, iOne, iTwo, iFew, iMany int
	for i := range icumsg.Options(w.t, w.i) {
		switch w.t[i].Type {
		case icumsg.TokenTypeOptionNumber:
			// The option name includes the '='.
			name := w.t[i+1].String(w.m, w.t)
			v, err := strconv.ParseFloat(name[1:], 64)
			if err != nil {
				// The tokenizer validated the number, which leaves values
				// beyond the float64 range that no finite argument matches.
				continue
			}
			if !hasExact {
				w.line("switch {")
				hasExact = true
			}
			w.line("case pluralExact(args[%d], %s):",
				argIndex.Index, strconv.FormatFloat(v, 'g', -1, 64))
			w.i = i
			w.writePluralOption(number)
		case icumsg.TokenTypeOptionZero:
			iZero = i
		case icumsg.TokenTypeOptionOne:
			iOne = i
		case icumsg.TokenTypeOptionTwo:
			iTwo = i
		case icumsg.TokenTypeOptionFew:
			iFew = i
		case icumsg.TokenTypeOptionMany:
			iMany = i
		case icumsg.TokenTypeOptionOther:
			iOther = i
		}
	}

	if hasExact {
		w.line("default:")
		w.depth++
	}
	w.line("switch pluralCategory(%s, %s, %s) {", rule, w.decimalVar(), number)
	for _, c := range []struct {
		index int
		label string
	}{
		{iZero, "case plural.Zero:"},
		{iOne, "case plural.One:"},
		{iTwo, "case plural.Two:"},
		{iFew, "case plural.Few:"},
		{iMany, "case plural.Many:"},
		{iOther, "default:"},
	} {
		if c.index != 0 {
			w.line("%s", c.label)
			w.i = c.index
			w.writePluralOption(number)
		}
	}
	w.line("}")
	if hasExact {
		w.depth--
		w.line("}")
	}
	w.i = t.IndexEnd + 1 // Skip the whole block.
}

// writePluralOption writes the body of a plural case, whose # writes number,
// the Go expression of the argument minus the offset.
func (w *Writer) writePluralOption(number string) {
	indexEnd := w.t[w.i].IndexEnd
	w.depth++
	defer func() {
		w.depth--
		w.i = indexEnd + 1
	}()
	w.i++
	for w.i < indexEnd {
		t := w.t[w.i]
		switch t.Type {
		case icumsg.TokenTypeLiteral:
			for s, numberSign := range iterLiteralParts(t.String(w.m, w.t), true) {
				if numberSign {
					w.line("n, err = writeNumber(w, %s, %s)", w.decimalVar(), number)
				} else {
					w.line("n, err = wrs(w, %q)", s)
				}
				w.writeCount()
			}
			w.i++
		case icumsg.TokenTypeSimpleArg:
			w.writeSimpleArg()
		case icumsg.TokenTypePlural:
			w.writePlural(false)
		case icumsg.TokenTypeSelectOrdinal:
			w.writePlural(true)
		case icumsg.TokenTypeSelect:
			w.writeSelect()
		default:
			w.i++
		}
	}
}

func (w *Writer) writeSelect() {
	t := w.t[w.i]
	if o := w.i + 2; w.t[o].Type == icumsg.TokenTypeOptionOther &&
		w.t[o].IndexEnd+1 == t.IndexEnd {
		// Only the option other, as in the message of a TIK with a {name}.
		w.i = o + 1
		w.writeExpr(w.t[o].IndexEnd)
		w.i = t.IndexEnd + 1
		return
	}
	argNameToken := w.t[w.i+1].String(w.m, w.t)
	argIndex, err := parseArgName(argNameToken)
	if err != nil {
		panic(err)
	}

	// sv takes both a string and a String, the argument of a {name}.
	// A varN_gender select switches on the gender of argument N.
	if argIndex.Gender {
		w.line("switch _, g := sv(args[%d]); g {", argIndex.Index)
	} else {
		w.line("switch v, _ := sv(args[%d]); v {", argIndex.Index)
	}
	for i := range icumsg.Options(w.t, w.i) {
		if w.t[i].Type == icumsg.TokenTypeOptionOther {
			w.line("default:")
			w.i = i + 1
		} else if argIndex.Gender {
			w.line("case %s:", genderConst(w.t[i+1].String(w.m, w.t)))
			w.i = i + 2
		} else {
			w.line("case %q:", w.t[i+1].String(w.m, w.t))
			w.i = i + 2
		}
		w.depth++
		w.writeExpr(w.t[i].IndexEnd)
		w.depth--
	}
	w.line("}")
	w.i = t.IndexEnd + 1 // Skip the whole block.
}
