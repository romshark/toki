package pluginhost

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/romshark/icumsg"

	"github.com/romshark/toki/internal/icu"
	"github.com/romshark/toki/plugin/pluginpb"
)

var ErrUnsupportedICU = errors.New("unsupported ICU message")

// Parts returns the parts of the ICU message msg, which tokens holds the tokens of.
// An empty message has no parts.
func Parts(msg string, tokens []icumsg.Token) ([]*pluginpb.Part, error) {
	c := converter{m: msg, t: tokens}
	return c.parts(0, len(tokens), false)
}

// converter converts the tokens t of the ICU message m.
type converter struct {
	m string
	t []icumsg.Token
}

// parts returns the parts of the tokens in [start, end). pluralStyle reports
// whether they make up a plural option, where '#' is the number of the plural.
func (c *converter) parts(start, end int, pluralStyle bool) ([]*pluginpb.Part, error) {
	var parts []*pluginpb.Part
	text := func(s string) {
		if len(parts) > 0 {
			if t, ok := parts[len(parts)-1].Kind.(*pluginpb.Part_Text); ok {
				t.Text += s
				return
			}
		}
		parts = append(parts, &pluginpb.Part{Kind: &pluginpb.Part_Text{Text: s}})
	}
	for i := start; i < end; {
		t := c.t[i]
		switch t.Type {
		case icumsg.TokenTypeLiteral:
			for s, number := range icu.LiteralParts(t.String(c.m, c.t), pluralStyle) {
				if !number {
					text(s)
					continue
				}
				parts = append(parts, &pluginpb.Part{Kind: &pluginpb.Part_PluralNumber{
					PluralNumber: new(pluginpb.PluralNumber),
				}})
			}
			i++
		case icumsg.TokenTypeSimpleArg:
			a, next, err := c.argument(i)
			if err != nil {
				return nil, err
			}
			parts = append(parts,
				&pluginpb.Part{Kind: &pluginpb.Part_Argument{Argument: a}})
			i = next
		case icumsg.TokenTypePlural, icumsg.TokenTypeSelectOrdinal:
			p, err := c.plural(i)
			if err != nil {
				return nil, err
			}
			parts = append(parts, &pluginpb.Part{Kind: &pluginpb.Part_Plural{Plural: p}})
			i = t.IndexEnd + 1
		case icumsg.TokenTypeSelect:
			s, err := c.selectArg(i)
			if err != nil {
				return nil, err
			}
			parts = append(parts, &pluginpb.Part{Kind: &pluginpb.Part_Select{Select: s}})
			i = t.IndexEnd + 1
		default:
			return nil, fmt.Errorf("%w: unexpected %s", ErrUnsupportedICU, t.Type)
		}
	}
	return parts, nil
}

// argument returns the argument of the simple argument at index i
// and the index of the token after it.
func (c *converter) argument(i int) (a *pluginpb.Argument, next int, err error) {
	name, err := icu.ParseArgName(c.t[i+1].String(c.m, c.t))
	if err != nil {
		return nil, 0, err
	}
	a = &pluginpb.Argument{Index: int32(name.Index), Format: pluginpb.Format_FORMAT_TEXT}
	next = i + 2
	if next >= len(c.t) || !icu.IsArgType(c.t[next].Type) {
		return a, next, nil
	}
	typ := c.t[next]
	next++
	var style icumsg.Token
	if next < len(c.t) && icu.IsArgStyle(c.t[next].Type) {
		style = c.t[next]
		next++
	}
	switch typ.Type {
	case icumsg.TokenTypeArgTypeNumber:
		switch {
		case style.Type == 0:
			a.Format = pluginpb.Format_FORMAT_NUMBER
		case style.Type == icumsg.TokenTypeArgStyleInteger:
			a.Format = pluginpb.Format_FORMAT_INTEGER
		case style.Type == icumsg.TokenTypeArgStyleSkeleton &&
			style.String(c.m, c.t) == "::currency/auto":
			a.Format = pluginpb.Format_FORMAT_CURRENCY
		default:
			return nil, 0, fmt.Errorf("%w: number style %q",
				ErrUnsupportedICU, style.String(c.m, c.t))
		}
	case icumsg.TokenTypeArgTypeDate, icumsg.TokenTypeArgTypeTime:
		a.Format = pluginpb.Format_FORMAT_DATE
		if typ.Type == icumsg.TokenTypeArgTypeTime {
			a.Format = pluginpb.Format_FORMAT_TIME
		}
		switch style.Type {
		case icumsg.TokenTypeArgStyleFull:
			a.Style = pluginpb.Style_STYLE_FULL
		case icumsg.TokenTypeArgStyleLong:
			a.Style = pluginpb.Style_STYLE_LONG
		case 0, icumsg.TokenTypeArgStyleMedium: // ICU defaults to medium.
			a.Style = pluginpb.Style_STYLE_MEDIUM
		case icumsg.TokenTypeArgStyleShort:
			a.Style = pluginpb.Style_STYLE_SHORT
		default:
			return nil, 0, fmt.Errorf("%w: %s style %q",
				ErrUnsupportedICU, typ.String(c.m, c.t), style.String(c.m, c.t))
		}
	default:
		return nil, 0, fmt.Errorf("%w: argument type %q",
			ErrUnsupportedICU, typ.String(c.m, c.t))
	}
	return a, next, nil
}

// plural returns the plural or selectordinal at index i.
func (c *converter) plural(i int) (*pluginpb.Plural, error) {
	name, err := icu.ParseArgName(c.t[i+1].String(c.m, c.t))
	if err != nil {
		return nil, err
	}
	p := &pluginpb.Plural{
		Index:   int32(name.Index),
		Ordinal: c.t[i].Type == icumsg.TokenTypeSelectOrdinal,
	}
	if o := c.t[i+2]; o.Type == icumsg.TokenTypePluralOffset {
		if p.Offset, err = strconv.ParseUint(o.String(c.m, c.t), 10, 64); err != nil {
			return nil, fmt.Errorf("%w: offset: %w", ErrUnsupportedICU, err)
		}
	}
	for o := range icumsg.Options(c.t, i) {
		opt := new(pluginpb.PluralOption)
		body := o + 1
		switch t := c.t[o]; t.Type {
		case icumsg.TokenTypeOptionNumber:
			// The option name includes the '='.
			body = o + 2
			v, err := strconv.ParseFloat(c.t[o+1].String(c.m, c.t)[1:], 64)
			if err != nil {
				// The tokenizer validated the number, which leaves values beyond
				// the float64 range that no finite argument matches.
				continue
			}
			opt.Selector = &pluginpb.PluralOption_Exact{Exact: v}
		default:
			opt.Selector = &pluginpb.PluralOption_Category{
				Category: pluralCategory(t.Type),
			}
		}
		if opt.Parts, err = c.parts(body, c.t[o].IndexEnd, true); err != nil {
			return nil, err
		}
		p.Options = append(p.Options, opt)
	}
	return p, nil
}

func pluralCategory(t icumsg.TokenType) string {
	switch t {
	case icumsg.TokenTypeOptionZero:
		return "zero"
	case icumsg.TokenTypeOptionOne:
		return "one"
	case icumsg.TokenTypeOptionTwo:
		return "two"
	case icumsg.TokenTypeOptionFew:
		return "few"
	case icumsg.TokenTypeOptionMany:
		return "many"
	}
	return "other"
}

// selectArg returns the select at index i.
func (c *converter) selectArg(i int) (*pluginpb.Select, error) {
	name, err := icu.ParseArgName(c.t[i+1].String(c.m, c.t))
	if err != nil {
		return nil, err
	}
	s := &pluginpb.Select{Index: int32(name.Index), Gender: name.Gender}
	for o := range icumsg.Options(c.t, i) {
		opt := &pluginpb.SelectOption{Value: "other"}
		body := o + 1
		if c.t[o].Type == icumsg.TokenTypeOption {
			opt.Value = c.t[o+1].String(c.m, c.t)
			body = o + 2
		}
		if opt.Parts, err = c.parts(body, c.t[o].IndexEnd, false); err != nil {
			return nil, err
		}
		s.Options = append(s.Options, opt)
	}
	return s, nil
}
