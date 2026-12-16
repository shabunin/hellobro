# onerender, for pages as their sites have them

What lays out and draws a web page the way its style sheets say
(`web/look`): [onerender](https://pkg.go.dev/recursiveai.org/go/onerender)
1.5.0, with the modules it's made of, onehtml 1.6.1 (HTML, CSS) and
oneimage 1.1.0 (pictures, drawing). All Go, no cgo. MIT or Apache-2.0, as
you like: each module's LICENSE files are with it. Its fonts are Red Hat's
Liberation, OFL: `onerender/defaultfonts/NOTICE.md`.

They're copies, not the published modules (`replace` in go.mod), because
those don't build for the Kobo and take it too long. Left out of them:
tests, test data, generators, and packages we don't use (PDF,
accessibility, the command). What's changed is in `patches/`, written by
`patches/make.sh`:

- **All three**: constants that overflow a 32-bit `int`. They don't
  compile for ARM as published.
- **onehtml**: style sheets' custom properties are shared by the elements
  that inherit them, not copied to each (GitHub's front page: 724 MB to
  261, and 1.9 s of styles to 0.7 on the PC); the cache of properties is an
  array in pages; properties are looked up by hash; rules for
  `::before` and the like are found by class, not all tried.
- **onerender**: `::marker`, `::before` and `::after` that can't show have
  no styles worked out; `raster.Options.FlatShadows`, a hairline for a
  blurred shadow, as e-ink makes a smear of it and it was most of the
  drawing; only the Liberation fonts in `defaultfonts`; `Options.Stopped`
  ends a layout nobody wants any more; `Page.HitMap` finds what's at many
  places with the page gone through once; no notes are kept of invalid
  declarations; elements share their styles at any pixel ratio, not only 1,
  and a size's declaration isn't looked for again where the cascade knows
  it (a third off the layout's time); `Page.SetViewportHeight` keeps the
  styles; a box laid out twice knows where it's scrolled to.
- **oneimage**, and onerender's drawing: `Pixmap.FillRect` fills plain
  rectangles without the path rasteriser (a third or more off a windowful's
  time).

The changes give the same pixels as the published ones (seven sites
compared, before the shadows), and their tests were run on them whole, with
the parts left out here still there.

For a newer version: copy the modules, leave the same things out, apply
the patches (`patch -p1 -d onehtml < patches/onehtml.patch`), and drop those
it no longer needs.
