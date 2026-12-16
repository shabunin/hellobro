// Package symbols is Noto Sans Symbols 2, unchanged (its license is in
// OFL.txt): the signs programs draw their screens with, which the
// terminal's own font hasn't got.
package symbols

import _ "embed"

//go:embed NotoSansSymbols2-Regular.ttf
var TTF []byte
