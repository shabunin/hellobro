# Changelog

All notable changes to this library are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project
follows [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.6.1] - 2026-12-09

Bug fixes only; the exported API is unchanged.

### Fixed
- `--x: inherit` on a custom property registered with `inherits: false` takes the parent's computed value. It used to compute to the initial value. `unset` on such a property still gives the initial value (CSS Cascade 5, section 7.3).
- `display: math` computes to `math` (an inline-level math box), and to `block math` when blockified, instead of `block math` always (CSS Display 3, section 2).
- The `background` shorthand accepts `text` and `border-area` as the clip, before or after an origin box. A lone clip-only value sets `background-origin` to `border-box` (CSS Backgrounds 4). The whole declaration used to be dropped.
- With `text-orientation: upright` in `vertical-rl` or `vertical-lr` the used direction is `ltr`, so logical properties, including logical keyframe properties, map as for `ltr` there whatever `direction` computes to (CSS Writing Modes 4, section 5.1). Children still inherit the computed `direction`.
- A gradient that does not match its grammar drops the declaration, in `background`, `background-image`, `mask-image` and the other image properties, so an earlier declaration stands: unknown angle units such as `90degree`, `to` with two sides on one axis, a hint first, last or next to another hint, more than two positions on a stop, a bad `in` interpolation, and the like (CSS Images 3 and 4, section 3). A single colour stop is valid.
- `url()` written with an escaped name (`U\72 l("a.png")`) is `url()`, and the computed value is written `url("a.png")` in either case. A `url()` or other block left open at the end of the style sheet is closed in the computed value.
- `letter-spacing` accepts a percentage of the font size and keeps it in the computed value (CSS Text 4, section 7.2).
- `animation-name: ''`, and an empty string in the `animation` shorthand, are invalid: an empty string is not a keyframes name (CSS Animations 1, section 3.2).
- An important `revert-layer` rolls back by layer order, so it also skips the important declarations of later layers, which rank below it (CSS Cascade 5, section 7.3). In a keyframe, `revert-layer` gives the element's author-level value and `revert` the user-level one, instead of the initial value.
- `@supports at-rule(@name)` is supported for the at-rules the library reads, escapes in the name included. `selector()` is unsupported when a forgiving `:is()`, `:where()`, `:has()` or `:not()` holds an invalid item (CSS Conditional 4 and 5, section 2.3).
- Media queries take calculations for `resolution` (`calc(2x - 96dpi)`), for ratios (`calc(2 * 59) / 79`) and for `grid` and other integer features, and `sign()` and `abs()` work in them, with font-relative lengths at the initial font size (Media Queries 4, section 2.4.3).
- Nesting: a forgiving list that names `&` in an item it dropped (`:is(.a, !&)`) still makes the selector contain a nesting selector, so it is not made relative to the parent; a nesting selector inside `:has()` is invalid when the parent selector itself holds `:has()` (CSS Nesting 1, section 3); and `&` in `@scope (&)` inside a style rule is that rule's selector instead of the document element.
- `:lang(0)`, and a `:lang()` list holding a bare number, are invalid selectors (Selectors 4, section 9.1).
- `css.Color.NRGBA` returns white or black for a `lab()` or `lch()` colour at 100% or 0% lightness (and beyond) whatever its chroma, as for `oklab()` and `oklch()` (CSS Color 4, section 13.2).

## [1.6.0] - 2026-12-09

### Added
- Declarative shadow roots: a `<template shadowrootmode>` attaches a shadow root to its host while parsing (`WithDeclarativeShadowRoots`, on by default). `Node.ShadowRoot`, `Node.Host`, `Node.ShadowRootInfo` (a `ShadowRootInfo` with `Mode`, `DelegatesFocus`, `Clonable`, `Serializable` and `ManualSlots`; `ShadowMode` is `ShadowOpen` or `ShadowClosed`), `Node.ContainingShadowRoot`, `Document.ShadowRoots`, `Document.HasShadowRoots`, and the node kind `ShadowRootNode`, which has no parent and is reached only through its host.
- Slots and the flat tree: `Node.IsSlot`, `Node.AssignedSlot`, `Node.AssignedNodes`, `Node.FlatParent`, `Node.FlatChildren`, `Node.FlatDescendants`.
- Shadow-scoped cascade: per-tree style sheets, `:host`, `:host()`, `:host-context()`, `::slotted()`, `::part()` with `exportparts`, `:has-slotted`, context ordering, and inheritance through the flat tree.
- `@scope (:host)` in a shadow root: the host is the scoping root, so `:scope` styles it and rules inside the scope reach the tree.
- `Node.FlatNextSibling` and `Node.FlatPrevSibling`: constant-time steps along the flat tree.
- The accessibility tree follows the flat tree: shadow content appears under its host, slotted nodes where their slot is, and light nodes no slot takes are left out. The checker's own DOM walks are not yet flat.
- `Styles.FirstLineStyle`: the style an element has on the first line of its block, so `em` resolves against the `::first-line` font size.
- Chained pseudo-elements (CSS Pseudo-Elements 4, section 4.1): `::before::marker` and `::after::marker` are valid selectors, and `Styles.PseudoStyle(n, "before::marker")` returns the marker's style, which inherits from the `::before` (or from the element when no rule styles it). `::slotted(<compound>)::before`, `::slotted(...)::after` and `::part(name)::before` style that pseudo-element of the slotted or exported element, in the tree the rule is written in; `Selector.PseudoElement` reports a chain as `before::marker`.
- Tree-scoped names (CSS Shadow 1, section 4.2): a `@keyframes` rule in a shadow root's sheet belongs to that tree and no longer leaks into `Styles.Keyframes`, which now answers for the document's own tree. `Styles.KeyframesFor(n, name)` and `Styles.KeyframesIn(tree, name)` resolve a name from the tree of the declaration that set it, then the tree of the shadow host, outwards; `ResolveAnimations` and `ResolveKeyframes` use that lookup, and `ChangedKeyframes` reports shadow-tree changes too.
- For tree-scoped `@font-face`, `@counter-style` and the like, which a renderer reads from the sheets: `Styles.ReferenceTree(n, prop)` names the tree a reference such as `font-family` belongs to (inherited references keep the tree they were set in), `Document.TreeScopes(n)` lists the trees to search in order, and `Document.StylesheetsIn(root)` returns the `<style>` sheets of a shadow tree, which `Document.Stylesheets` leaves out.

### Changed
- `Styles.Keyframes` now answers only for the document's own tree: `@keyframes` rules in a shadow root's style sheets no longer leak into it. Use `Styles.KeyframesFor` or `Styles.KeyframesIn` to find a name from a shadow tree.

### Fixed
- `flex-basis` with a unitless non-zero number or a negative length, and a negative `flex-grow` or `flex-shrink`, are invalid and dropped.
- A `flex` shorthand with an invalid component is dropped whole (`flex: 0 0 4` is two factors and a bad basis), and a `calc()` that resolves to a number is a flex factor: a negative result clamps to zero and `calc(infinity)` to the largest supported value (CSS Values 4, section 10.7).
- A declaration with a bad `var()` fallback is now invalid, as the CSS specifications say, so an earlier declaration of the property wins and `@supports` reports it unsupported. Bad means a top-level `;` or `!`, a bad string or url, or `!important` inside the fallback. An empty fallback, or a `;` or `!` inside brackets, stays valid. `var(1px)` parses and names no custom property, so its fallback applies; `--` alone is not a custom property name.
- A registered `<color>` custom property that holds `light-dark()` now follows the element's used `color-scheme`, including a scheme the element sets itself.

## [1.5.0] - 2026-12-08

### Added

- `FontQuery` carries `WritingMode` and `TextOrientation`. In upright vertical text `ch` is the advance of "0" down the column (CSS Values 4, section 6.1.1), so a `FontMetricsFunc` that has both advances can answer with the vertical one when the query says so. Without a measurement, `ch` there is 1em (the zero is 0.5em wide by 1em tall) instead of half an em.

### Fixed

- The fallback of `anchor()` and `anchor-size()` may hold anchor functions of its own, also inside `calc()`, to a nesting of 8; `top: anchor(top, anchor(--a1 bottom))` was dropped (CSS Anchor Positioning 1, sections 3.2 and 5.1). A deeper one is invalid.
- `font-synthesis` sets `font-synthesis-position` with the other three, so `font-synthesis: none` turns the position synthesis off too (CSS Fonts 4, section 7).
- The one-side border shorthands, `border-block-start`, `border-inline-end` and the rest, take width, style and colour in any order, as `border` does (CSS Logical Properties 1, section 4.4); only the order width, style, colour worked.
- A position set through the `background` shorthand reads back from `background-position` as the pair of its axes (`calc(100% - 358px) 8px`); it read as empty (CSS Backgrounds 3, section 3.6).
- `currentcolor` inside a colour function is the element's `color`: `color-mix(in oklab, currentColor 10%, #0000)` and `rgb(from currentcolor r g b / 50%)` were invalid. A `border` or `border-right` declaration with such a colour was dropped whole, width and style included, and the border vanished; `border-inline-end: 1px dashed color-mix(...)` kept its width and style but fell back to `currentcolor` (CSS Color 5, sections 3 and 4). In `color` itself it is the inherited color.

## [1.4.0] - 2026-12-08

### Added

- The `::column` pseudo-element (CSS Multi-column 2, section 4.8). The selector is valid, `@supports selector(::column)` is true, and `Styles.PseudoStyle(n, "column")` returns the style the column boxes of a multi-column container share. Only `scroll-margin` (and its longhands), `scroll-snap-align`, `scroll-snap-stop` and custom properties apply; other declarations are ignored. An element that is not a multi-column container has none.
- Anchor functions survive the cascade (CSS Anchor Positioning 1, sections 3.2 and 5.1). `anchor()` is a value of the inset properties (`top`, `left`, `right`, `bottom` and the logical insets, `inset` and its shorthands), `anchor-size()` of those, the margin properties and the sizing properties (`width`, `height`, `min-*`, `max-*` and the logical sizes). They are operands of `calc()`, `min()`, `max()` and `clamp()`, and the computed value keeps them as text with the arguments normalised (`calc(anchor(--a right) + 5px)`, `anchor(--a 50%, 16px)`); the fallback length is computed, the function is not, since it needs layout. A bad argument, or a function in another property, drops the declaration.
- `Styles.PositionTry(name)` returns the winning `@position-try` rule of a dashed name as a `PositionTryRule`: its declarations of the properties the draft allows (position-anchor, position-area, insets, margins, sizes and the self-alignment properties) with shorthands split into longhands, its origin and layer. `!important` declarations and other properties are left out. `anchor-name`, `anchor-scope`, `position-anchor`, `position-area`, `position-try-*` and `position-visibility` were already known properties.
- `line-clamp` and `-webkit-line-clamp` expand to `max-lines`, `block-ellipsis` and `continue` (CSS Overflow 4, sections 5.1 and 5.1.1), so when both are set the one later in the cascade order decides all three, and either reads back from the longhands. `max-lines` and `block-ellipsis` are typed.

### Fixed

- `Styles.WithContext` reused the shared styles when only the viewport size changed while a media size was set, so `vw` and `vh` kept the old viewport. The viewport size now counts as a change of context (Values 4 section 6.1.2).
- `currentcolor` inherits as the keyword for `outline-color`, and for the entries of a rule colour list (`column-rule-color: currentcolor, red` and the row and `rule-color` forms): a child that says `inherit` resolves the keyword against its own `color` rather than taking the parent's resolved colour (Color 4 section 4.4).
- `list-style-type` is validated (CSS Lists 3 section 3.3; Counter Styles 3 section 6): `none`, a string, a counter style name, or `symbols()` with a valid type and enough symbols. An invalid value, such as `symbols(a b c)` or `symbols(numeric '0')`, is dropped, so the earlier declaration stands; the `list-style` shorthand checks its type the same way.
- The `background` shorthand checks its position with the grammar of `background-position`: `0 0 1em` and the like (a third value after lengths) drop the declaration, and the four-value form `right 10px bottom 20px` expands to the right edge offsets (Backgrounds 3 section 3.6).
- `currentcolor` in `box-shadow` and `text-shadow`, written or implied by an omitted colour, inherits as the keyword: a child that says `inherit` resolves it against its own `color`. A colour property whose parent had been read first kept the parent's resolved colour for `inherit`; the keyword form is now kept with each style.

## [1.3.0] - 2026-12-08

### Added

- `light-dark()` takes images: `background-image: light-dark(url(a), url(b))`, and in `mask-image`, `border-image-source`, `list-style-image` and the `background` shorthand. The color scheme in use picks the first or the second image; `light-dark()` inside a gradient resolves too.
- `::scroll-button()` pseudo-elements: the selector takes `*` or a direction (`up`, `down`, `left`, `right`, `block-start`, `block-end`, `inline-start`, `inline-end`, `prev`, `next`) and is otherwise invalid. `Styles.PseudoStyle(n, "scroll-button(block-end)")` returns the style. A direction also matches the rules written for it in the other vocabulary (physical or flow-relative, by the element's writing mode and direction) and for `*`.
- The `grid-lanes` shorthand (an optional area string, a track list and the orientation, in any order) expands to `grid-template-columns`, `grid-template-rows`, `grid-template-areas` and `grid-lanes-direction`, and reads back from them.
- `WithXML` and `Document.XML`: for an XML document (XHTML) read with the HTML algorithm, attribute names keep their case and every lookup by name (`Node.Attribute`, `Node.Get`, attribute selectors, `attr()`) is exact. The library still has no XML parser: element names stay lower case and namespace prefixes are not resolved.
- `column-height` is typed (`auto` or a non-negative length), and `columns` takes a column height after a slash (`columns: 2 / 30px`, Multi-column 2).
- CSS Gap Decorations: `column-rule-width`, `-style` and `-color`, and the `row-rule-*` forms, are lists with `repeat(<integer>, ...)` and `repeat(auto, ...)` (at most one auto repeater, counts fold from `calc()` and are bounded at 1048576). The shorthands `column-rule`, `row-rule`, `rule`, `rule-width`, `rule-style`, `rule-color`, `rule-break` and `rule-visibility-items` expand to the longhands and read back when the longhands agree. The inset family (`column-rule-inset`, `-cap`, `-junction`, `-start`, `-end` and the `row-` and axis-less forms) accepts a length, a percentage or `overlap-join`, with the draft's one-slash two-part form. Typed reads: `ComputedStyle.GapRuleWidths`, `GapRuleStyles`, `GapRuleColors` (generic `GapList` with `Expand(n)`, the draft's assignment of values to gaps), `GapRules(axis, n)` (width, style and color of each gap) and `GapRuleInsets`. Rule lists do not interpolate item by item in keyframes yet.

### Changed

- `tab-size` given as a length computes to an absolute length (Text 3 section 6.2): `tab-size: 2em` at a 16px font size computes to `32px`, where 1.2.0 kept `2em`.

### Fixed

- `tab-size` takes only a non-negative number or length (Text 3 section 6.2): a percentage, a negative value or a keyword is invalid, so `tab-size: 0; tab-size: 100%` computes to 0.
- `StyleContext.MediaWidth` and `MediaHeight` give the width and height media features a size of their own, so a paged output can show media queries the default page area while `vw` and `vh` measure the actual page area (Paged Media 3 section 6). Zero keeps the viewport for both.
- Container query units in the length of an `@container` condition (`@container (min-width: 30cqw)`) measure the nearest container above the queried one, or the small viewport when there is none, instead of failing the condition.
- `calc()` multiplies and divides values of different dimensions as Values 4 §10.9 asks: `calc(1px * atan2(1, 1) / 1rad)` is `0.785398px`. A product that no division brings back to a single dimension or a number is invalid.

## [1.2.0] - 2026-12-07

### Added

- Container queries and container query units. `@container` rules (size, named, `not`/`and`/`or`, comma-separated lists of conditions, and `style()` queries) and the units `cqw`, `cqh`, `cqi`, `cqb`, `cqmin` and `cqmax` work once the host says how big each container is: `StyleContext.Containers` takes a `ContainerSizer` (`ContainerSizes` adapts a function) that gives a container's content-box size. `Styles.WithContainerSizes` restyles below the containers whose size changed and returns the elements whose style differs, so a layout loop can repeat until nothing changes. Without sizes a container query never matches and a container unit measures the small viewport. `container`, `container-name` and `container-type` are typed.
- Typed `attr()`: `type(<syntax>)`, a unit keyword, `number` and `raw-string`, substituted per element. `attr(<name> url)` is a `<url>` as the first argument of `target-counter()`, `target-counters()` and `target-text()`.
- Sizing functions: `fit-content(<length-percentage>)`, `-webkit-fill-available` and `calc-size()` on the sizing properties.
- Grid lanes: `display: grid-lanes` and `inline-grid-lanes` (also as `block grid-lanes` and `inline grid-lanes`), `fit-tolerance` and its older name `flow-tolerance`, `grid-lanes-direction` (`normal | [ row | column ] [ fill-reverse || track-reverse ]?`, computed in canonical order) and `grid-lanes-pack` (`normal | dense`). The `grid-lanes` shorthand of the older drafts is not read.
- The legacy `-webkit-device-pixel-ratio` media feature with its `-webkit-min-` and `-webkit-max-` forms, and `@supports font-tech()` and `font-format()`.

### Changed

- `text-transform` accepts `full-width` and `full-size-kana` (Text 3), in canonical order.
- `column-count` and `column-width` have typed grammars: zero, negative and non-integer counts are invalid, so `columns: 8 normal` is dropped.
- `column-rule-color: inherit` (and the other color properties whose initial value is `currentcolor`) inherits the keyword and resolves against the child's `color`.
- `grid-template-columns: masonry` is invalid.
- The default style sheet no longer carries the rules for a drop-down `select` with base appearance (minimum sizes from `calc-size()`, `::picker(select)`): base appearance is opt-in through `appearance: base-select`, which no selector can see, and the rules reshaped every select.

### Fixed

- A `style()` container query naming `--` alone no longer panics.
- A `select` is no longer 96px tall: the default sheet's list box rule (`block-size` from `size`, `overflow: auto`) applies only to a `select` rendered as a list box (`multiple`, or a `size` above 1), and its drop-down rules only to the others, as the HTML Rendering section says.
- `content: target-counter(attr(href url), page)` computes instead of being dropped.
- `@container (a), (b)` matches when any condition in the list holds (Conditional 5); each item may name its own container.
- Container query units inside gradients and other image values (`background-image`, `mask-image`, `border-image-source`, `list-style-image`) are resolved against the element's containers when their sizes are known.
- A container query unit in `font-size` measures the element's containers instead of the small viewport.
- `css.ParseColor` no longer panics on a font- or viewport-relative length in a
  color channel (`lch(0em 0 0)`, `rgb(1rem 0 0)`, `lch(1vw 0 0)`, or a unit
  written with an escape). A length is not valid in a color channel (CSS Color
  4 section 4), so the call returns an error, as the cascade already treats
  the same text in a stylesheet or style attribute as an invalid declaration.
  The same fix covers the color reader the accessibility checker uses.

## [1.1.1] - 2026-12-03

### Added

- `ComputedStyle.SpecifiedDisplay`: the element's `display` as declared, in the
  short form `Get` uses, before blockification. A float, an absolutely
  positioned element, the root element and a flex or grid item compute to a
  block-level `display` (CSS Display 3 section 2.7), so `Get("display")` on a
  float declared `inline-flex` reads `flex`; `SpecifiedDisplay` still reads
  `inline-flex`, which tells a caller the inner display type.

### Fixed

- `steps()` keeps `jump-start`, `jump-none` and `jump-both` as written when
  serialized (`steps(2, jump-start)`, no longer `steps(2, start)`); `jump-end`
  and `end` still read as `steps(2)`.
- `object-position` takes a unitless `0` as the offset in its three- and
  four-value forms (`top 0 right 1px` is `calc(100% - 1px) 0px`, no longer
  refused and reset to `50% 50%`).
- `background-size` computes as browsers report it: a single value is the value
  and `auto` (`10px` is `10px auto`), two `auto`s are `auto`, and lengths are in px
  (`1em` is `16px auto`). A negative or malformed size is invalid.
- The `background-*` longhand lists (`background-position-x` and `-y`, `-size`,
  `-repeat`, `-clip`, `-origin`, `-attachment`, `-blend-mode`) read back as long
  as the `background-image` list: a longer list is cut, and a shorter one repeats
  from its start (`background-position: left, right` with one image reads `0%`
  for `background-position-x`).

### Notes

- The initial `font-family` stays `serif`. Browsers take it from the platform's
  default font settings, so it is not fixed by a standard; callers that need
  another default set `font-family` on the root.

## [1.1.0] - 2026-12-03

### Added

- `Styles.Registrations` and `PropertyRegistration`: the document's `@property`
  rules (CSS Properties and Values API 1). A registered custom property now takes
  its initial value when nothing sets it, does not inherit when `inherits` is
  false, and has a value that does not match its syntax treated as unset; a
  matching value is computed to its canonical form (`calc(1px + 2px)` is `3px`).
  `ResolveAnimations` reports a registered custom property that a keyframe sets,
  so a caller can interpolate it by its syntax.
- `font` takes the system font keywords (`caption`, `icon`, `menu`,
  `message-box`, `small-caption`, `status-bar`), as Chrome reports them on Linux:
  a 16px Arial in the normal style and weight.
- The `table` element's `border` attribute sets the four border widths (1px when
  the value does not parse).
- `WithFontMetrics`, `FontQuery`, `FontMetrics` and `FontMetricsFunc`: the caller
  measures the primary font, and the `ex`, `ch`, `cap` and `ic` units (and the
  root-relative `rex`, `rch`, `rcap` and `ric`) take its x-height, zero advance,
  cap height and ideograph advance. Without it, or for a measurement the
  function leaves at zero, the estimates stay (half an em, 0.7 em, one em).
  `font-size` in `ex` is relative to the parent's font.
- `ComputedStyle.InvalidDeclarations` and `Styles.InvalidDeclarations`, with
  `InvalidDeclaration`: the declarations that won the cascade but are invalid at
  computed-value time (a `var()` that does not fit the property, a shorthand
  that does not expand after substitution, a custom property that refers to
  nothing or does not fit its registered syntax), with their source.

### Changed

- Several computed values now read back in the forms browsers report, so code
  that compared serialized values from 1.0.0 sees new strings: multi-word
  `font-family` names are quoted, `font-stretch` is a percentage, a numeric
  `line-height` reads as px through `Get` (descendants still inherit the
  number), animation times are in seconds, `object-position` and
  `background-position-x`/`-y` keywords become percentages, and px lengths are
  written with six significant digits. Details under Fixed.

### Fixed

- Media features with a length now match in `vw`, `vh`, `vmin`, `vmax` (and the
  small, large and dynamic forms) and with `calc()`, `min()`, `max()` and
  `clamp()`, including on the left of a range: `(min-width: 50vw)`,
  `(min-width: calc(400px + 400px))`.
- `width: calc(50% - 10px)` no longer drops the length term of a sum with a
  percentage in a non-negative property.
- The default style sheet no longer sets `unicode-bidi: bidi-override` on every
  element: that block applies to ISO-8859-8 documents only. Block elements are `isolate`
  and `bdo` is `isolate-override`, as the HTML Standard's rules say.
- The default style sheet's table rules apply "only if border is not equivalent
  to zero": cells of `table[border=0]` no longer get a 1px inset border.
- Medium `monospace` is 13px: a font family list that is the generic `monospace`
  alone uses the fixed default size (`pre`, `code`, `kbd`, `samp`, `tt`), with the
  keyword scale of that size, and `em`, `larger`, `smaller` and inheritance
  under a parent that is not monospace start from the parent's size scaled to
  it. `ui-monospace`, named families and lists with other families keep 16px.
- `columns`, `grid-area`, `grid-row` and `grid-column` set their longhands.
  `place-content`, `place-items` and `place-self` keep `safe` and `unsafe`.
  `font-variant` and `font-synthesis` are expanded, and `font` resets the
  `font-variant-*` longhands instead of inheriting them. `column-width` has the
  initial value `auto`.
- `var()` in `padding-inline`, `padding-block`, `margin-inline`, `margin-block`,
  `inset-inline`, `inset-block` and the `border-inline-*` and `border-block-*`
  shorthands now substitutes into the physical longhands.
- A quoted `url('...')` in the `background` shorthand (a data: URL included)
  no longer makes `background-image` compute to `none`.
- `animation-delay` reads back the delay list, also when set through the
  `animation` shorthand.
- In `ResolveAnimations`, `box-shadow` is one animated property (not its
  `box-shadow-*` longhands) and `font-stretch` keeps that name (not `font-width`).
- The default style sheet is regenerated from the current HTML Standard text.
- `word-spacing` takes a percentage and keeps it in the computed value.
- `border-*-width: inherit` takes the width the parent specified, not the 0 the
  parent reads when it has no border style (the child's own style still decides
  whether the width applies); with nothing specified above it is `medium`, 3px.
- `align-items` and `justify-items` refuse `anchor-center` (`align-self` and
  `justify-self` keep it); `page` takes an identifier and refuses a string;
  `text-transform` takes `none`, `capitalize`, `uppercase` and `lowercase`
  alone, so `full-width` and `full-size-kana` are invalid, as in Chrome 156.
- An unquoted `font-family` name of several words that starts with a generic
  family or a CSS-wide keyword (`serif x`) is invalid, and the declaration is
  dropped; `x serif` is still a family name.
- Easing functions serialize as browsers do: `steps(4, end)` is `steps(4)`,
  `step-start` is `steps(1, start)`, `step-end` is `steps(1)`, and `linear()`
  lists every stop with its input (`linear(0 0%, 0.5 50%, 1 100%)`; a stop with
  two inputs becomes two stops).
- `object-position` computes as a position: keywords become percentages, an
  offset from the right or bottom edge becomes `calc(100% - 10px)`, lengths are
  in px, and a `calc()` sum puts the percentage first.
- `text-align` takes `-webkit-left`, `-webkit-center` and `-webkit-right`; the
  default sheet makes `center` and `caption` `-webkit-center`, and `th` centred
  unless its parent aligns text some other way. The engine keyword
  `-internal-center` stands for that last rule and is accepted from any source.
- `text-indent` takes `hanging` and `each-line`, in either order, and computes
  them after the length.
- The color scheme of an element decides its system colors and `light-dark()`:
  `color-scheme` is read (`normal` is light; `dark` is dark; `light dark` follows
  the host's preference; `only` is kept and serialized last). An element without
  `color-scheme` stays light under a dark host, as Chrome does. The initial
  `color` follows the scheme of the root element.
- The system colors have Chrome's values (`ButtonBorder` black, `Highlight`
  `rgba(0, 65, 198, 0.8)`, `SelectedItem` `#1967d2`, `GrayText` gray), and the
  deprecated system colors compute as CSS Color 4 section 6.3 maps them
  (`Menu`, `Window`, `InfoBackground`, `Background` are `Canvas`; `ThreeDFace`
  and `ButtonHighlight` are `ButtonFace`; `ActiveBorder` and `WindowFrame` are
  `ButtonBorder`; `WindowText` is `CanvasText`), in the light and dark scheme.
- The default style sheet's `table[border]` rules read the attribute as an
  integer: `border=05` is a border of 5, `border=" 0"` and `border=0px` are
  none. Their specificity is that of `table[border]`, so `table[frame]` rules
  after them win again.
- `font-family` prints a family name that is more than one word, or that needs
  escaping, as a quoted string (`"Open Sans", fantasy`, `"Times New Roman"`),
  as browsers do; a single identifier stays bare, also when it was quoted.
- `font-stretch` computes to a percentage (`condensed` is `75%`, `normal` is
  `100%`), also through the `font` shorthand.
- A numeric `line-height` reads as the length it multiplies out to under the
  element's font size (`1.5` at 16px is `24px`), also through the `font`
  shorthand; descendants still inherit the number.
- `animation-duration` with no duration computes to `0s` for an animation on
  the document timeline (it stays `auto` with a scroll, view or `none`
  timeline), and `animation-delay` is written in seconds (`100ms` is `0.1s`).
- `background-position-x` and `-y` compute as positions: keywords are
  percentages, `0` is `0px`, an offset from the right or bottom edge is
  `calc(100% - 10px)`, and a sum puts the percentage first.
- Registered custom properties compute `<angle>` to `deg`, `<time>` to `s` and
  `<resolution>` to `dppx`, and resolve font-relative lengths against the
  element's own font size.
- Lengths in px are written with six significant digits, as browsers do
  (`13.3333px`, `37.7953px`).
- The default style sheet gives text inputs `1px 2px` padding, a 2px inset border
  and the text cursor, buttons `1px 6px` padding and the default cursor,
  `textarea` the monospace font and `resize: both`, `label` the default cursor,
  and `meter` and `progress` `display: inline-block`.

## [1.0.0] - 2026-12-02

First release.

### Added

- `onehtml/encoding`: the Encoding Standard as a package of its own. `Lookup`
  by label, `All`, `FromContentType`; `Encoding.Decode` (the standard's
  "decode" with error count, byte order mark handling and an `OffsetMap` between
  text and byte offsets) and `Encoding.Encode` (the "html" error mode);
  streaming `Decoder` and `Encoder` with `Bytes`, `String`, `Reader` and
  `Writer`, correct on any chunk boundary.
- `onehtml`: the WHATWG HTML parser (tokenizer, tree construction in full,
  fragments, foreign content, templates, parse errors, the Encoding Standard's
  detection and decoders), a read-only DOM in a flat arena with value
  handles, serialization, and iterator-based traversal.
- `onehtml/css`: the CSS Syntax tokenizer and parser as a public syntax tree
  (`ParseStylesheet`, `ParseBlockContents`, `ParseDeclarations`, `ParseRule`,
  `ParseDeclaration`, `ParseValue`, `ParseValues`, `ParseAnPlusB`) with exact
  byte ranges for every token, comment, rule and declaration, typed views of
  `@import`, `@layer`, `@namespace`, `@container` and `@charset`, canonical
  serialization (`SerializeIdent`, `SerializeString`, `ComponentValues.String`),
  and parse limits (`WithMaxInput`, `WithMaxTokens`, `WithMaxNesting`).
- `onehtml/css`: media query lists (`ParseMediaQueries`: canonical text, per-query
  facts, evaluation against an `Environment`) and `@supports` conditions
  (`ParseSupports`, `DeclarationSupported`, `WithSelectorSupport`).
- `WithSheetEnvironmentCharset`: the encoding of the linking document as the last
  resort when decoding a stylesheet's bytes.
- Selectors Level 4 (`CompileSelector`, `Select`, `Matches`, `Closest`, `:has()`,
  `:is()`, `:where()`, `:nth-child(… of S)` and the rest), with limits on
  selector size and complexity.
- The CSS cascade: CSS Syntax 3 parsing, `@media`, `@supports`, `@layer`,
  `@scope`, nesting, custom properties with `var()`, `calc()`, Color 4/5, the
  user-agent sheet from the HTML rendering section, and computed values
  serialized as `getComputedStyle` gives them. Linked sheets are supplied by
  the caller; the library never fetches.
- A mutable layer: immutable snapshots, `Editor`, `Document.Apply`, change sets,
  and `Styles.Restyle`, which follows an edit incrementally.
- Lossless editing: `Rewrite` splices only the edited byte ranges into the
  original document and verifies the result by parsing it again; the family
  edit-file format (`ReadEditFile`, `Replay`); `Stylesheet` for `<style>` and
  linked sheets.
- `onehtml/accessibility`: the accessibility tree a browser gives screen readers
  (WAI-ARIA 1.2, HTML-AAM, Accessible Name and Description 1.2, Core-AAM,
  SVG-AAM), a reading view and navigation lists.
- `onehtml/accessibility/validation`: an accessibility checker over every
  WCAG level (2.0, 2.1, 2.2; A, AA, AAA) with rules labelled by ACT rule,
  axe rule and WCAG criterion, suggested fixes as edits, and exports to native
  JSON, axe-compatible JSON, SARIF 2.1.0 and EARL.
- Limits on input size, nesting depth, attribute count, node count, selector
  complexity, stylesheet size and edit-file size, checked before the work
  they guard. No panic and no hang on any input; traversals use explicit
  stacks.
- Animations: `Styles.Keyframes` with `KeyframesRule` and `KeyframeBlock`, `Styles.ResolveAnimations` and
  `ResolveKeyframes` with `ResolvedKeyframes`, and `Styles.ChangedKeyframes` to tell which `@keyframes`
  rules an edit changed.
- The `animation` shorthand sets its longhands.
- `onehtml/css` values: `ParseQuantity` (numbers, percentages, dimensions and `calc()` and the other math
  functions, with `LengthContext`, `WithPercentBase` and the `Accept` kinds), `ParseColor` (every Color 4 and 5
  syntax; `Color` with `Convert`, gamut-mapped `NRGBA`, `String`; `NewColor`), `ExpandShorthand`,
  `ValidDeclaration`, the property table (`LookupProperty`, `Properties`) and `var()` substitution
  (`SubstituteVars`, `ResolveCustomProperties`).
- DOM reads: `Node.ChildElements`, `ChildElementCount`, `FirstElementChild`, `LastElementChild`,
  `NextElementSibling`, `PrevElementSibling`, `DescendantElements`, `TagName`, `ID`, `ClassName`,
  `Classes`, `HasClass`, `Contains`, `IsConnected`, `RootNode`, `ComparePosition` with
  `DocumentPosition`, `ElementsByTagName`, `ElementsByTagNameNS`, `ElementsByClassName`,
  `AttributeNS`, `Document.ElementByID`.
- Source map: `Attr.QualifiedName`, `Attr.NameSpan`, `Node.DataSpan`, `Node.AnchorSpan` and
  `Node.Provenance` with the `Provenance` flags (implied, cloned, reparented, attributes merged,
  self-closing, merged text, synthesized).
- Parsing: `WithContentType`, `WithDefaultEncoding` and `WithPrescanLimit`;
  `SniffEncoding` reports the encoding a parse starts with; the limits
  `MaxFormattingElements`, `MaxTotalAttributes` and `MaxOffsetRuns`;
  `FragmentContext.InsideForm`, `IntegrationPoint` and `QuirksMode`, and
  `FragmentContextOf` to take a context from an element; `ParseError.TreeConstruction`.
- Tokenizer: byte ranges for tag, doctype and processing-instruction names and
  for every attribute (`TokenAttr.Quote`, `Duplicates`), `SetForeignContent`,
  `Err`, and `WithLimits` for `NewTokenizer`.
- Editing: `WithMaxEdits`, `WithMaxInsertedLength` and `WithMaxVerifications`
  for `Rewrite` (and, through `WithRewriteOptions`, `Replay`);
  `RewriteResult.Verifications`, `Changes` and `SheetReports`;
  `ReplayResult.Details` and `Rewrite`; `NewEditFile` to save in-memory edits
  as an envelope; `Edit.WithMeta`; `SetStyleKeepImportant`;
  `MarshalEditFile` takes `WithEditFileIndent`.
- Locators: `LocatorIndex.Verify`, `Fingerprint.Compare`, `Fingerprint.PathText`,
  `NormalizeText`, `IsGeneratedName`, and `accessibility.Node.Locator`.
  Text and comment targets carry an anchor.
- Accessibility: `AXTree.Update`, `AXTree.WithContext` and `UpdateInfo`; `AXTree.Diff` and
  `ReadingView.Diff` with `TreeDiff` and `ReadingViewDiff`. Updating rebuilds the tree and reports why.
- Accessibility tree: `WithMaxNameLength`, `WithMaxIDReferences` and `WithMaxOwnsWork`;
  `Node.Autofocus`, `Labels`, `RoleOrigin`, `Relations`, `Focus` and `Diagnostics`;
  `AXTree.FocusOrder`, `Hidden`, `Diagnostics` and `ElementRole` (with `WithHasAccessibleName` and the
  `WithMaxRole…` options); the `url` property, resolved with the URL Standard (`LinkEntry.URL` too);
  `WriteChromeJSON` for a Chrome-shaped export; `ReadingView.Text`.
- Rendered facts: `ParseFacts` takes `FactsOption`s (`FactsLimits`); `FactsError` and `ErrFacts`;
  `Facts.Map` with `FactsMap`, `ParseBackgroundSamples` and `FactsFromBoxes`. With facts, date, time, month,
  week and datetime-local inputs, meters and image buttons get the nodes a browser draws inside them.
- The ARIA role, state and property tables of the tree and the checker now come from one table
  generated from WAI-ARIA 1.3, DPUB-ARIA and Graphics ARIA.

- Editor: `CreateFragment`, `Clone`, `ParseFragment`, `PrependChild`, `RemoveChild`,
  `ReplaceChild`, `ReplaceChildren` (all or nothing), `SetInnerHTML`, `SetAttributeNS`,
  `ToggleAttribute`, `AddClass`, `RemoveClass`, `ToggleClass`, `SetStyle` and
  `RemoveStyle`; fragment nodes insert their children; `EditError.Kind` with
  `EditKind`; `Document.Edit` takes `WithEditorLimits` (`EditorLimits`).
  `Change.Classes`, `Change.InlineStyle` (`StyleDelta`) and `Change.InTemplate`;
  `ChangeSet.Impact` (`StyleImpact`) and `ChangeSet.Merge`.

- Validation: 41 more rules (landmarks, `region`, `skip-link`, headings, lists,
  definition lists, `accesskeys`, `hidden-content`, `server-side-image-map`,
  `focus-order-semantics`, the role name rules, `aria-allowed-role`,
  `aria-text`, `aria-braille-equivalent`, `aria-roledescription`,
  `label-title-only`, `form-field-multiple-labels`, `image-redundant-alt`,
  `scope-attr-valid` with its fix, and the table rules); `target-size` asks
  for rendered facts. `Checker.Recheck` and `Report.Recheck`;
  `Report.SuggestedEditFile` and the `suggestedEdits` envelope in the native
  export; `Result.FactsUsed`; `WithTree`; `LookupProfile`, `Profiles`,
  `Profile.Criteria`, `Profile.Version`, `Profile.Level`; the WCAG, ACT and
  axe tables (`ACTRules`, `LookupACTRule`, `AxeRules`, `LookupAxeRule`,
  `ParseACTTestCases`, `Criterion.ID`, `Criterion.Guideline`,
  `Criterion.Automation`).
- `onehtml/accessibility/aria`: the WAI-ARIA taxonomy as a public package. `LookupRole`, `Roles`, `ParseRole`, `LookupProperty` and `Properties` return small read-only `Role` and `Property` handles: module (WAI-ARIA, Digital Publishing, Graphics), abstract roles, superclasses and `IsA`, required context and owned elements (`OwnedClosure`), required, supported, deprecated and prohibited attributes, name-from rules, implicit values, value types, tokens and defaults, and `Property.Valid` to check a value against its type.

### Notes

- One sentinel for limits: `onehtml.ErrLimit`, `css.ErrLimit` and `encoding.ErrLimit` are the
  same value, so `errors.Is(err, onehtml.ErrLimit)` matches every limit error of the
  module. Each package's `LimitError` has the same `{Limit, Max}` fields.
- Pure Go, standard library only, no cgo, no `unsafe`; Go 1.24 or newer.
- The library opens no files and makes no network requests, and it never
  runs script.
