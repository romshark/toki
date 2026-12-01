package gengo

import (
	"fmt"
	"strconv"

	"github.com/romshark/toki/internal/icu"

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
		w.printf("return wrs(w, %q)\n", icu.UnescapeLiteral(s))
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
		w.printf("n, err = wrs(w, %q);\n", icu.UnescapeLiteral(s))
		w.println("if err != nil {return written, err}; written += n;")
		return
	}

	for w.i < endIndex {
		t := w.t[w.i]
		switch t.Type {
		case icumsg.TokenTypeLiteral:
			w.printf("n, err = wrs(w, %q)\n", icu.UnescapeLiteral(t.String(w.m, w.t)))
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
	arg, err := icu.ParseArgName(argNameToken)
	if err != nil {
		// This should never happen because argument names are checked
		// before the Go bundle code is generated.
		panic(err)
	}
	if w.i+2 >= len(w.t) || !icu.IsArgType(w.t[w.i+2].Type) {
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
					w.printf("s := %s.FmtCurrency(c.Amount, 2, c.Type);\n",
						w.translatorVar)
					w.println("n, err = wrs(w, s);")
					w.println("if err != nil {return written, err}; written += n;")
					w.println("}")
				default:
					panic(fmt.Errorf("unsupported number skeleton: %q", s))
				}
			case icumsg.TokenTypeArgStyleInteger:
				w.printf("switch a := args[%d].(type) {\n", arg.Index)
				w.printf("case int,uint,int8,uint8,int16,uint16,"+
					"int32,uint32,int64,uint64:"+
					"n, err = fmt.Fprintf(w, \"%s\", a);\n", "%d")
				w.printf("}\n")
				w.println("if err != nil {return written, err}; written += n;")
			default:
				panic(fmt.Errorf("unsupported number style: %q", tp.String()))
			}
			w.i += 4
			return
		}
		w.printf("switch a := args[%d].(type) {\n", arg.Index)
		w.printf("case float32,float64: n, err = fmt.Fprintf(w, \"%s\", a);\n", "%g")
		w.printf("}\n")
		w.println("if err != nil {return written, err}; written += n;")
		w.i += 3
		return
	case icumsg.TokenTypeArgTypeDate:
		w.writeArgDate(arg.Index)
		return
	case icumsg.TokenTypeArgTypeTime:
		w.writeArgTime(arg.Index)
		return
	}

	tokStyle := w.t[w.i+3]
	if !icu.IsArgStyle(tokStyle.Type) {
		// Argument type only.
		w.i += 3
		w.printf("n, err = wrs(w, args[%d].(string));\n", arg.Index)
		w.println("if err != nil {return written, err}; written += n;")
		return
	}
	// This should never happen
	panic(tokStyle.Type.String())
}

func (w *Writer) writeArgDate(argIndex int) {
	tokStyle := w.t[w.i+3]
	w.i += 4
	switch tokStyle.Type {
	case icumsg.TokenTypeArgStyleFull:
		w.printf("n, err = io.WriteString(w, %s.FmtDateFull(args[%d].(time.Time)));",
			w.translatorVar, argIndex)
	case icumsg.TokenTypeArgStyleLong:
		w.printf("n, err = io.WriteString(w, %s.FmtDateLong(args[%d].(time.Time)));",
			w.translatorVar, argIndex)
	case icumsg.TokenTypeArgStyleMedium:
		w.printf("n, err = io.WriteString(w, %s.FmtDateMedium(args[%d].(time.Time)));",
			w.translatorVar, argIndex)
	case icumsg.TokenTypeArgStyleShort:
		w.printf("n, err = io.WriteString(w, %s.FmtDateShort(args[%d].(time.Time)));",
			w.translatorVar, argIndex)
	default:
		// This should never happen because this switch is exhaustive.
		panic(tokStyle.Type.String())
	}
	w.println("if err != nil {return written, err}; written += n;")
}

func (w *Writer) writeArgTime(argIndex int) {
	tokStyle := w.t[w.i+3]
	w.i += 4
	switch tokStyle.Type {
	case icumsg.TokenTypeArgStyleFull:
		w.printf("n, err = io.WriteString(w, %s.FmtTimeFull(args[%d].(time.Time)));",
			w.translatorVar, argIndex)
	case icumsg.TokenTypeArgStyleLong:
		w.printf("n, err = io.WriteString(w, %s.FmtTimeLong(args[%d].(time.Time)));",
			w.translatorVar, argIndex)
	case icumsg.TokenTypeArgStyleMedium:
		w.printf("n, err = io.WriteString(w, %s.FmtTimeMedium(args[%d].(time.Time)));",
			w.translatorVar, argIndex)
	case icumsg.TokenTypeArgStyleShort:
		w.printf("n, err = io.WriteString(w, %s.FmtTimeShort(args[%d].(time.Time)));",
			w.translatorVar, argIndex)
	default:
		// This should never happen because this switch is exhaustive.
		panic(tokStyle.Type.String())
	}
	w.println("if err != nil {return written, err}; written += n;")
}

func (w *Writer) writePlural(ordinal bool) {
	t := w.t[w.i]
	argNameToken := w.t[w.i+1].String(w.m, w.t)
	argIndex, err := icu.ParseArgName(argNameToken)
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

	getterFunc := "pluralRuleCardinal"
	if ordinal {
		getterFunc = "pluralRuleOrdinal"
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
			w.writePluralOption(argIndex, offset)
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
	// The plural rule applies to the argument minus the offset.
	if offset != 0 {
		w.printf("switch %s(%s, subtract(args[%d], %d)) {\n",
			getterFunc, w.translatorVar, argIndex.Index, offset)
	} else {
		w.printf("switch %s(%s, args[%d]) {\n",
			getterFunc, w.translatorVar, argIndex.Index)
	}
	if iZero != 0 {
		w.println("case locales.PluralRuleZero:")
		w.i = iZero
		w.writePluralOption(argIndex, offset)
	}
	if iOne != 0 {
		w.println("case locales.PluralRuleOne:")
		w.i = iOne
		w.writePluralOption(argIndex, offset)
	}
	if iTwo != 0 {
		w.println("case locales.PluralRuleTwo:")
		w.i = iTwo
		w.writePluralOption(argIndex, offset)
	}
	if iFew != 0 {
		w.println("case locales.PluralRuleFew:")
		w.i = iFew
		w.writePluralOption(argIndex, offset)
	}
	if iMany != 0 {
		w.println("case locales.PluralRuleMany:")
		w.i = iMany
		w.writePluralOption(argIndex, offset)
	}
	if iOther != 0 {
		w.println("default:")
		w.i = iOther
		w.writePluralOption(argIndex, offset)
	}
	w.println("};")
	if hasExact {
		w.println("};")
	}
	w.i = t.IndexEnd + 1 // Skip the whole block.
}

func (w *Writer) writePluralOption(arg icu.ArgName, offset uint64) {
	indexEnd := w.t[w.i].IndexEnd
	defer func() { w.i = indexEnd + 1 }()
	w.i++
	for w.i < indexEnd {
		t := w.t[w.i]
		switch t.Type {
		case icumsg.TokenTypeLiteral:
			for s, numberSign := range icu.LiteralParts(t.String(w.m, w.t), true) {
				if numberSign {
					if offset != 0 {
						w.printf(
							"n, err = fmt.Fprintf(w, %q, subtract(args[%d], %d));\n",
							"%v", arg.Index, offset,
						)
						w.println("if err != nil {return written, err}; written += n;")
						continue
					} else {
						w.printf(
							"n, err = fmt.Fprintf(w, %q, args[%d]);\n",
							"%v", arg.Index,
						)
						w.println("if err != nil {return written, err}; written += n;")
						continue
					}
				}
				w.printf("n, err = wrs(w, %q);\n", s)
				w.println("if err != nil {return written, err}; written += n;")
			}
			w.i++
		case icumsg.TokenTypeSimpleArg:
			w.writeSimpleArg()
		case icumsg.TokenTypePlural,
			icumsg.TokenTypeSelect,
			icumsg.TokenTypeSelectOrdinal:
			w.writeExpr(indexEnd)
			w.i = t.IndexEnd + 1
		default:
			w.i++
		}
	}
}

func (w *Writer) writeSelect() {
	t := w.t[w.i]
	argNameToken := w.t[w.i+1].String(w.m, w.t)
	argIndex, err := icu.ParseArgName(argNameToken)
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
