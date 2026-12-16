package script

import (
	"testing"
	"time"

	"github.com/grafana/sobek"
)

// Sets of nearly all there is, case not minded: pkg.go.dev has them, and
// each took a fifth of a second, seconds on the Kobo, with regexp2 before
// 2.14.
func TestFold(t *testing.T) {
	vm := sobek.New()
	at := time.Now()
	v, err := vm.RunString(`
		var ok = 0;
		for (const r of [/(?!x)[^a-c]/i, /(?=.)[^\x00-\x40]/i, /(?!x)[\x80-￿]/i, /(?!x)[^\s"']+/i, /(?!x)[^]/i, /(?!x)[Ā-\u{10ffff}]/iu])
			ok += r.test("Ж") ? 1 : 0;
		ok += /(?!x)[^a-c]/i.test("B") ? 0 : 1;
		ok += /(?!x)[а-я]/i.test("Ж") ? 1 : 0;
		ok`)
	if err != nil || v.ToInteger() != 8 {
		t.Fatal(v, err)
	}
	t.Log(time.Since(at))
	if d := time.Since(at); d > 300*time.Millisecond {
		t.Errorf("took %v", d)
	}
}
