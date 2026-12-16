package style

import (
	"strings"

	"recursiveai.org/go/onehtml/internal/css"
)

// cssWide is a CSS-wide keyword (CSS Cascade 5 §7).
type cssWide uint8

const (
	wideNone cssWide = iota
	wideInitial
	wideInherit
	wideUnset
	wideRevert
	wideRevertLayer
)

func wideFromIdent(s string) cssWide {
	switch asciiLower(s) {
	case "initial":
		return wideInitial
	case "inherit":
		return wideInherit
	case "unset":
		return wideUnset
	case "revert":
		return wideRevert
	case "revert-layer":
		return wideRevertLayer
	}
	return wideNone
}

// value is a token range with its CSS-wide keyword, if the whole value is one.
type value struct {
	t      *css.Tokens
	lo, hi int
	kw     cssWide
}

func newValue(t *css.Tokens, lo, hi int) value {
	lo, hi = t.TrimWS(lo, hi)
	v := value{t: t, lo: lo, hi: hi}
	if hi == lo+1 && t.Kind(lo) == css.Ident {
		v.kw = wideFromIdent(t.Value(lo))
	}
	return v
}

// textValue tokenizes text as a value. Used for synthesized values (initial
// values, substitution results, shorthand pieces).
func textValue(s string) (value, bool) {
	t, err := css.Tokenize(s, nil)
	if err != nil {
		return value{}, false
	}
	return newValue(t, 0, len(t.Toks)), true
}

func (v value) cursor() *cur { return &cur{t: v.t, i: v.lo, hi: v.hi} }

func (v value) text() string { return v.t.Text(v.lo, v.hi) }

func (v value) empty() bool { return v.hi <= v.lo }

// serializeTokens writes a token range the way untyped values are reported:
// whitespace runs collapsed to one space, commas followed by one space,
// strings in double quotes, url() with a quoted argument, comments dropped
// (inserting an empty comment only where two tokens would otherwise fuse).
// It is linear in the range.
func serializeTokens(t *css.Tokens, lo, hi int) string {
	var b strings.Builder
	lo, hi = t.TrimWS(lo, hi)
	prevEnd := int32(-1)
	space := false // a space is owed before the next token
	var open []int // openers whose block has not ended yet
	for i := lo; i < hi; i++ {
		tok := &t.Toks[i]
		for len(open) > 0 && int(t.Toks[open[len(open)-1]].B) <= i {
			open = open[:len(open)-1]
		}
		switch tok.Kind {
		case css.Whitespace:
			space = b.Len() > 0
			prevEnd = tok.End
			continue
		case css.Comma:
			b.WriteString(", ")
			space = false
			for i+1 < hi && t.Kind(i+1) == css.Whitespace {
				i++
			}
			prevEnd = tok.End
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		} else if prevEnd >= 0 && tok.Start > prevEnd && b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
			b.WriteString("/**/") // a comment sat between two tokens: keep them apart
		}
		if len(open) > 0 && tok.Kind == css.RParen && int(t.Toks[open[len(open)-1]].B) == i+1 && isURLFunction(t, open[len(open)-1]) {
			// Whitespace inside url( ... ) is not part of the value.
			s0 := b.String()
			b.Reset()
			b.WriteString(strings.TrimRight(s0, " "))
		}
		switch tok.Kind {
		case css.Function:
			// An escaped name is written plainly, so consumers see url( and
			// the like however the source spelled it (Syntax 3 section 4.3.4).
			if isURLFunction(t, i) {
				b.WriteString("url(")
			} else if tok.Flags&css.FlagEscaped != 0 {
				b.WriteString(css.SerializeIdent(t.Value(i)) + "(")
			} else {
				b.WriteString(t.Raw(i))
			}
			open = append(open, i)
			if isURLFunction(t, i) {
				for i+1 < hi && t.Kind(i+1) == css.Whitespace {
					i++
				}
				prevEnd = t.Toks[i].End
				continue
			}
		case css.LParen, css.LBracket, css.LBrace:
			b.WriteString(t.Raw(i))
			open = append(open, i)
		case css.String:
			b.WriteString(css.SerializeString(t.Value(i)))
		case css.URL:
			b.WriteString("url(" + css.SerializeString(t.Value(i)) + ")")
		default:
			b.WriteString(t.Raw(i))
		}
		prevEnd = tok.End
	}
	// Blocks still open at the end of the input are closed there
	// (Syntax 3 section 5.4.7).
	out := strings.TrimRight(b.String(), " ")
	for k := len(open) - 1; k >= 0; k-- {
		o := open[k]
		if t.Toks[o].Flags&css.FlagClosed != 0 {
			continue
		}
		switch t.Toks[o].Kind {
		case css.LBracket:
			out += "]"
		case css.LBrace:
			out += "}"
		default:
			out += ")"
		}
	}
	return out
}

// isURLFunction reports whether token i is the quoted form of url(...).
func isURLFunction(t *css.Tokens, i int) bool {
	return t.Kind(i) == css.Function && asciiEq(t.Value(i), "url")
}
