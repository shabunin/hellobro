// Package defaultfonts carries Liberation Sans, Serif and Mono 2.1.5, byte for
// byte as released under the SIL Open Font License 1.1. hellobro's copy leaves
// out upstream's other fonts (see ../../README.md).
package defaultfonts

import (
	_ "embed"

	"recursiveai.org/go/onerender"
)

//go:embed LiberationMono-Bold.ttf
var liberationMonoBoldData []byte

//go:embed LiberationMono-BoldItalic.ttf
var liberationMonoBoldItalicData []byte

//go:embed LiberationMono-Italic.ttf
var liberationMonoItalicData []byte

//go:embed LiberationMono-Regular.ttf
var liberationMonoRegularData []byte

//go:embed LiberationSans-Bold.ttf
var liberationSansBoldData []byte

//go:embed LiberationSans-BoldItalic.ttf
var liberationSansBoldItalicData []byte

//go:embed LiberationSans-Italic.ttf
var liberationSansItalicData []byte

//go:embed LiberationSans-Regular.ttf
var liberationSansRegularData []byte

//go:embed LiberationSerif-Bold.ttf
var liberationSerifBoldData []byte

//go:embed LiberationSerif-BoldItalic.ttf
var liberationSerifBoldItalicData []byte

//go:embed LiberationSerif-Italic.ttf
var liberationSerifItalicData []byte

//go:embed LiberationSerif-Regular.ttf
var liberationSerifRegularData []byte

func init() {
	onerender.RegisterFontPackage(Package())
}

// Package returns the base families: Liberation.
func Package() onerender.FontPackage {
	return onerender.FontPackage{
		Name: "default",
		Kind: onerender.PackageDefault,
		Files: []onerender.FontPackageFile{
			{Name: "LiberationMono-Bold.ttf", Data: liberationMonoBoldData},
			{Name: "LiberationMono-BoldItalic.ttf", Data: liberationMonoBoldItalicData},
			{Name: "LiberationMono-Italic.ttf", Data: liberationMonoItalicData},
			{Name: "LiberationMono-Regular.ttf", Data: liberationMonoRegularData},
			{Name: "LiberationSans-Bold.ttf", Data: liberationSansBoldData},
			{Name: "LiberationSans-BoldItalic.ttf", Data: liberationSansBoldItalicData},
			{Name: "LiberationSans-Italic.ttf", Data: liberationSansItalicData},
			{Name: "LiberationSans-Regular.ttf", Data: liberationSansRegularData},
			{Name: "LiberationSerif-Bold.ttf", Data: liberationSerifBoldData},
			{Name: "LiberationSerif-BoldItalic.ttf", Data: liberationSerifBoldItalicData},
			{Name: "LiberationSerif-Italic.ttf", Data: liberationSerifItalicData},
			{Name: "LiberationSerif-Regular.ttf", Data: liberationSerifRegularData},
		},
	}
}
