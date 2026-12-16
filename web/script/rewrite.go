package script

// Code the engine doesn't know, made code that it does: async generators,
// mostly, which esbuild writes as plain ones.

import (
	"cmp"
	"errors"
	"regexp"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/grafana/sobek"
)

// newer finds async generators. It may be in a string: then the code's only
// written again for nothing.
var newer = regexp.MustCompile(`\basync\s*(function\s*)?\*|\basync\s+function\s*\*`)

// superField finds a private field made with super: in a module the engine
// only says no to it when it's linked, too late to write it again.
var superField = regexp.MustCompile(`[;{}\s]#[\w$]+\s*=\s*[^;{}]*\bsuper\.`)

// older is src without what the engine lacks; and, plainer, without fields in
// classes either, as it doesn't take all that may be in one ("super").
func older(src string, module, plainer bool) (string, error) {
	o := api.TransformOptions{
		Loader: api.LoaderJS, Target: api.ES2022, LogLevel: api.LogLevelSilent, LegalComments: api.LegalCommentsNone, Charset: api.CharsetUTF8,
		Supported: map[string]bool{"async-generator": false, "for-await": false, "dynamic-import": true, "import-meta": true, "top-level-await": true},
	}
	if module {
		o.Format = api.FormatESModule
	}
	if plainer {
		for _, k := range []string{"field", "private-field", "private-method", "private-accessor", "private-brand-check", "static-field", "static-blocks",
			"private-static-field", "private-static-method", "private-static-accessor"} {
			o.Supported["class-"+k] = false
		}
	}
	r := api.Transform(src, o)
	if len(r.Errors) > 0 {
		return "", errors.New("SyntaxError: " + r.Errors[0].Text)
	}
	return string(r.Code), nil
}

// known has read take src, or what it comes to when it's written again.
func known[T any](src string, module bool, read func(src string) (T, error)) (T, error) {
	var first error
	ways := []bool{false, true}
	if superField.MatchString(src) {
		ways = ways[1:]
	} else if !newer.MatchString(src) {
		got, err := read(src)
		if err == nil {
			return got, nil
		}
		first = err
	}
	for _, plainer := range ways {
		old, err := older(src, module, plainer)
		if err != nil { // it's wrong, not new: the engine says better how
			break
		}
		got, err := read(old)
		if err == nil {
			return got, nil
		}
		first = cmp.Or(first, err)
	}
	if first != nil {
		var none T
		return none, first
	}
	return read(src)
}

// compile makes a classic script ready to run. It's done aside: a big one's
// takes a while.
func compile(name, src string) (*sobek.Program, error) {
	return known(src, false, func(src string) (*sobek.Program, error) { return sobek.Compile(name, src, false) })
}

func parseModule(name, src string, resolve sobek.HostResolveImportedModuleFunc) (*sobek.SourceTextModuleRecord, error) {
	return known(src, true, func(src string) (*sobek.SourceTextModuleRecord, error) { return sobek.ParseModule(name, src, resolve) })
}
