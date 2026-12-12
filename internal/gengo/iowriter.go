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

	if icuMsg == "" {
		w.printf("%s: nil,\n", id)
		return
	}

	w.printf("%s: func(w io.Writer, args ...any) (written int, err error) {\n", id)
	endIndex := len(w.t)
	if s := w.literalConcat(endIndex); s != "" {
		w.printf("return wrs(w, %q)\n", unescapeICULiteral(s))
	} else if endIndex == 0 {
		// No tokens but non-empty message. Write raw ICU as literal.
		w.printf("return wrs(w, %q)\n", icuMsg)
	} else {
		w.println("var n int;")
		w.writeExpr(endIndex)
		w.println("return written, nil;")
	}
	w.println("},")
}

func (w *Writer) writeExpr(endIndex int) {
	if s := w.literalConcat(endIndex); s != "" {
		w.println("_ = args")
		w.printf("n, err = wrs(w, %q);\n", unescapeICULiteral(s))
		w.println("if err != nil {return written, err}; written += n;")
		return
	}

	for w.i < endIndex {
		t := w.t[w.i]
		switch t.Type {
		case icumsg.TokenTypeLiteral:
			w.printf("n, err = wrs(w, %q)\n", unescapeICULiteral(t.String(w.m, w.t)))
			w.println("if err != nil {return written, err}; written += n;")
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
		w.printf("{s, _ := sv(args[%d]); n, err = wrs(w, s)};\n", arg.Index)
		w.println("if err != nil {return written, err}; written += n;")
		w.i += 2
		return
	}

	switch w.t[w.i+2].Type {
	case icumsg.TokenTypeArgTypeNumber:
		if w.i+3 < len(w.t) && isTokenArgStyle(w.t[w.i+3].Type) {
			switch tp := w.t[w.i+3].Type; tp {
			case icumsg.TokenTypeArgStyleSkeleton:
				switch s := w.t[w.i+3].String(w.m, w.t); s {
				case "::currency/auto":
					w.println("{")
					w.printf("c := args[%d].(toki.Currency);\n", arg.Index)
					w.printf("s, _ := number.Currency(%s, c.Type).Format(c.Amount);\n",
						w.localeVar())
					w.println("n, err = wrs(w, s);")
					w.println("if err != nil {return written, err}; written += n;")
					w.println("}")
				default:
					panic(fmt.Errorf("unsupported number skeleton: %q", s))
				}
			case icumsg.TokenTypeArgStyleInteger:
				// ICU writes the number rounded to an integer.
				w.printf("n, err = writeNumber(w, %s.WithFractionDigits(0, 0), "+
					"args[%d]);\n", w.decimalVar(), arg.Index)
				w.println("if err != nil {return written, err}; written += n;")
			default:
				panic(fmt.Errorf("unsupported number style: %q", tp.String()))
			}
			w.i += 4
			return
		}
		w.printf("n, err = writeNumber(w, %s, args[%d]);\n", w.decimalVar(), arg.Index)
		w.println("if err != nil {return written, err}; written += n;")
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
		w.printf("n, err = wrs(w, args[%d].(string));\n", arg.Index)
		w.println("if err != nil {return written, err}; written += n;")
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
	w.printf("n, err = wrs(w, datetime.%s(%s, datetime.%s)."+
		"Format(args[%d].(time.Time)));", format, w.localeVar(), length, argIndex)
	w.println("if err != nil {return written, err}; written += n;")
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
				w.println("switch {")
				hasExact = true
			}
			w.printf("case pluralExact(args[%d], %s):\n",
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
		w.println("default:")
	}
	w.printf("switch pluralCategory(%s, %s, %s) {\n", rule, w.decimalVar(), number)
	if iZero != 0 {
		w.println("case plural.Zero:")
		w.i = iZero
		w.writePluralOption(number)
	}
	if iOne != 0 {
		w.println("case plural.One:")
		w.i = iOne
		w.writePluralOption(number)
	}
	if iTwo != 0 {
		w.println("case plural.Two:")
		w.i = iTwo
		w.writePluralOption(number)
	}
	if iFew != 0 {
		w.println("case plural.Few:")
		w.i = iFew
		w.writePluralOption(number)
	}
	if iMany != 0 {
		w.println("case plural.Many:")
		w.i = iMany
		w.writePluralOption(number)
	}
	if iOther != 0 {
		w.println("default:")
		w.i = iOther
		w.writePluralOption(number)
	}
	w.println("};")
	if hasExact {
		w.println("};")
	}
	w.i = t.IndexEnd + 1 // Skip the whole block.
}

// writePluralOption writes a plural option, whose # writes number,
// the Go expression of the argument minus the offset.
func (w *Writer) writePluralOption(number string) {
	indexEnd := w.t[w.i].IndexEnd
	defer func() { w.i = indexEnd + 1 }()
	w.i++
	for w.i < indexEnd {
		t := w.t[w.i]
		switch t.Type {
		case icumsg.TokenTypeLiteral:
			for s, numberSign := range iterLiteralParts(t.String(w.m, w.t), true) {
				if numberSign {
					w.printf("n, err = writeNumber(w, %s, %s);\n", w.decimalVar(), number)
					w.println("if err != nil {return written, err}; written += n;")
					continue
				}
				w.printf("n, err = wrs(w, %q);\n", s)
				w.println("if err != nil {return written, err}; written += n;")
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
	argNameToken := w.t[w.i+1].String(w.m, w.t)
	argIndex, err := parseArgName(argNameToken)
	if err != nil {
		panic(err)
	}

	// sv takes both a string and a String, the argument of a {name}.
	// A varN_gender select switches on the gender of argument N.
	if argIndex.Gender {
		w.printf("switch _, g := sv(args[%d]); g {\n", argIndex.Index)
	} else {
		w.printf("switch v, _ := sv(args[%d]); v {\n", argIndex.Index)
	}
	for i := range icumsg.Options(w.t, w.i) {
		if w.t[i].Type == icumsg.TokenTypeOptionOther {
			// Default case.
			w.println("default:")
			w.i = i + 1
			w.writeExpr(w.t[i].IndexEnd)
			continue
		}
		// Named case.
		optionValStr := w.t[i+1].String(w.m, w.t)
		if argIndex.Gender {
			w.printf("case %s:\n", genderConst(optionValStr))
		} else {
			w.printf("case %q:\n", optionValStr)
		}
		w.i = i + 2
		w.writeExpr(w.t[i].IndexEnd)
	}
	w.println("};")
	w.i = t.IndexEnd + 1 // Skip the whole block.
}
