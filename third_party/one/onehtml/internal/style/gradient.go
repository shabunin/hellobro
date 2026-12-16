package style

import "recursiveai.org/go/onehtml/internal/css"

// Gradient syntax (CSS Images 3 section 3 and CSS Images 4 section 3). A
// gradient that does not match its grammar makes the whole declaration invalid
// at parse time, so an earlier declaration of the property survives
// (CSS Syntax 3 section 5: a declaration that fails to parse is dropped).

// gradientKind names the grammar of a gradient function, or 0 for any other
// function.
func gradientKind(name string) byte {
	n := asciiLower(name)
	if len(n) > 10 && n[:10] == "repeating-" {
		n = n[10:]
	}
	switch n {
	case "linear-gradient":
		return 'l'
	case "radial-gradient":
		return 'r'
	case "conic-gradient":
		return 'c'
	}
	return 0
}

// gradientsValid reports whether every gradient written directly in the
// comma-free range lo..hi is well formed.
func gradientsValid(t *css.Tokens, lo, hi int) bool {
	for i := lo; i < hi; i = t.Next(i) {
		if t.Kind(i) != css.Function {
			continue
		}
		if k := gradientKind(t.Value(i)); k != 0 {
			a, b := t.Inner(i)
			if !validGradient(t, k, a, b) {
				return false
			}
		}
	}
	return true
}

// words lists the non-whitespace component values of lo..hi.
func gradientWords(t *css.Tokens, lo, hi int) []int {
	var w []int
	for i := lo; i < hi; i = t.Next(i) {
		if t.Kind(i) != css.Whitespace {
			w = append(w, i)
		}
	}
	return w
}

func isGradLength(t *css.Tokens, i int) bool {
	switch t.Kind(i) {
	case css.Percentage:
		return true
	case css.Number:
		return t.Number(i) == 0
	case css.Dimension:
		return isLengthUnit(asciiLower(t.Unit(i)))
	case css.Function:
		return isMathFn(asciiLower(t.Value(i)))
	}
	return false
}

func isGradAngle(t *css.Tokens, i int, zero bool) bool {
	switch t.Kind(i) {
	case css.Number:
		return zero && t.Number(i) == 0
	case css.Dimension:
		switch asciiLower(t.Unit(i)) {
		case "deg", "grad", "rad", "turn":
			return true
		}
	case css.Function:
		return isMathFn(asciiLower(t.Value(i)))
	}
	return false
}

func isLengthUnit(u string) bool {
	switch u {
	case "px", "em", "rem", "ex", "rex", "ch", "rch", "cap", "rcap", "ic", "ric", "lh", "rlh",
		"vw", "vh", "vi", "vb", "vmin", "vmax", "svw", "svh", "svi", "svb", "svmin", "svmax",
		"lvw", "lvh", "lvi", "lvb", "lvmin", "lvmax", "dvw", "dvh", "dvi", "dvb", "dvmin", "dvmax",
		"cm", "mm", "q", "in", "pt", "pc", "cqw", "cqh", "cqi", "cqb", "cqmin", "cqmax":
		return true
	}
	return false
}

func gradIdent(t *css.Tokens, i int) string {
	if t.Kind(i) != css.Ident {
		return ""
	}
	return asciiLower(t.Value(i))
}

// interpolation consumes "in <space> [<hue-method> hue]" at w[k:] and returns
// the index after it, or -1.
func gradInterp(t *css.Tokens, w []int, k int) int {
	if k >= len(w) || gradIdent(t, w[k]) != "in" || k+1 >= len(w) {
		return -1
	}
	sp := gradIdent(t, w[k+1])
	if _, ok := spaceByName(sp); !ok {
		return -1
	}
	k += 2
	if sp == "hsl" || sp == "hwb" || sp == "lch" || sp == "oklch" {
		if k+1 < len(w) && gradIdent(t, w[k+1]) == "hue" {
			switch gradIdent(t, w[k]) {
			case "shorter", "longer", "increasing", "decreasing":
				k += 2
			}
		}
	}
	return k
}

// gradPosition consumes a <position> (one to four components) at w[k:].
func gradPosition(t *css.Tokens, w []int, k int) int {
	n := 0
	for k < len(w) && n < 4 {
		switch gradIdent(t, w[k]) {
		case "left", "right", "top", "bottom", "center":
		case "":
			if !isGradLength(t, w[k]) {
				return -1
			}
		default:
			if n == 0 {
				return -1
			}
			return k
		}
		k++
		n++
	}
	if n == 0 {
		return -1
	}
	return k
}

// gradConfig reports whether the words form the leading configuration of a
// gradient of kind k (the part before the colour stops).
func gradConfig(t *css.Tokens, kind byte, w []int) bool {
	if len(w) == 0 {
		return false
	}
	p := 0
	interp := false
	tryInterp := func() {
		if !interp {
			if q := gradInterp(t, w, p); q >= 0 {
				p, interp = q, true
			}
		}
	}
	tryInterp()
	switch kind {
	case 'l':
		if p < len(w) {
			if gradIdent(t, w[p]) == "to" {
				p++
				var a [2]string
				n := 0
				for n < 2 && p < len(w) {
					id := gradIdent(t, w[p])
					if id != "left" && id != "right" && id != "top" && id != "bottom" {
						break
					}
					a[n] = id
					n++
					p++
				}
				if n == 0 {
					return false
				}
				if n == 2 && (a[0] == "left" || a[0] == "right") == (a[1] == "left" || a[1] == "right") {
					return false
				}
			} else if isGradAngle(t, w[p], true) {
				p++
			}
		}
	case 'r':
		shape, size := false, false
		for p < len(w) {
			id := gradIdent(t, w[p])
			switch {
			case (id == "circle" || id == "ellipse") && !shape:
				shape = true
				p++
				continue
			case (id == "closest-side" || id == "closest-corner" || id == "farthest-side" || id == "farthest-corner") && !size:
				size = true
				p++
				continue
			case id == "" && isGradLength(t, w[p]) && !size:
				size = true
				p++
				if p < len(w) && gradIdent(t, w[p]) == "" && isGradLength(t, w[p]) {
					p++
				}
				continue
			}
			break
		}
		if p < len(w) && gradIdent(t, w[p]) == "at" {
			q := gradPosition(t, w, p+1)
			if q < 0 {
				return false
			}
			p = q
		}
	case 'c':
		if p < len(w) && gradIdent(t, w[p]) == "from" {
			if p+1 >= len(w) || !isGradAngle(t, w[p+1], true) {
				return false
			}
			p += 2
		}
		if p < len(w) && gradIdent(t, w[p]) == "at" {
			q := gradPosition(t, w, p+1)
			if q < 0 {
				return false
			}
			p = q
		}
	}
	tryInterp()
	return p == len(w)
}

// gradStop classifies one comma-separated entry of a colour-stop list: 's' for
// a colour stop (a colour and at most two positions), 'h' for a transition
// hint (one position), 0 for anything else.
func (s *colorCtx) gradStop(t *css.Tokens, kind byte, w []int) byte {
	if len(w) == 0 {
		return 0
	}
	pos := func(i int) bool {
		if kind == 'c' {
			if t.Kind(i) == css.Percentage {
				return true
			}
			return isGradAngle(t, i, true)
		}
		return isGradLength(t, i)
	}
	if len(w) == 1 && pos(w[0]) {
		return 'h'
	}
	first := w[0]
	if t.Kind(first) == css.Ident && asciiEq(t.Value(first), "currentcolor") {
		// accepted as written
	} else {
		c := &cur{t: t, i: first, hi: t.Next(first)}
		if _, ok := s.parseColor(c); !ok {
			return 0
		}
	}
	if len(w) > 3 {
		return 0
	}
	for _, i := range w[1:] {
		if !pos(i) {
			return 0
		}
	}
	return 's'
}

// validGradient checks the arguments of one gradient function.
func validGradient(t *css.Tokens, kind byte, lo, hi int) bool {
	if lo >= hi {
		return false
	}
	var segs [][]int
	ok := true
	t.SplitComma(lo, hi, func(a, b int) bool {
		w := gradientWords(t, a, b)
		if len(w) == 0 {
			ok = false
			return false
		}
		segs = append(segs, w)
		return true
	})
	if !ok || t.Kind(hi-1) == css.Comma {
		return false
	}
	cc := &colorCtx{hasCurrent: true}
	// The first entry is a configuration when it is not a colour stop.
	if cc.gradStop(t, kind, segs[0]) != 's' && gradConfig(t, kind, segs[0]) {
		segs = segs[1:]
	}
	if len(segs) == 0 {
		return false
	}
	prevHint := true // the first entry must be a stop, never a hint
	for i, w := range segs {
		switch cc.gradStop(t, kind, w) {
		case 0:
			return false
		case 'h':
			if prevHint || i == len(segs)-1 {
				return false
			}
			prevHint = true
		default:
			prevHint = false
		}
	}
	return true
}
