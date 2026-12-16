# The browser, inside

How to use it is in [usage.md](usage.md#browser). This is how it's made.

## A page's way to the screen

1. `web.Client.Get` gets the bytes (http, https, a file, a directory as a
   page of links). Cookies are in memory only.
2. `web.Open` parses them (`x/net/html`, as browsers do) into a tree:
   `web.Page`. The tree stays, it *is* the page.
3. `Page.Flow` walks the tree and makes `book` blocks of it, as a
   browser's own style sheet would: headings, lists, code, pictures. It
   leaves out the site's menus, unless the whole page is asked for. A
   site's CSS isn't read, but for `display: none` in a `style`.
4. `book.Layout` sets the blocks in pages, as a book's chapter.
5. `webwin.go` draws a page or two of them; `webnav.go` has the way back,
   the pictures and the start page; `webex.go` the `:` commands.

1 to 3 are done in a process of their own (below), 4 aside, and so is a
tap: hellobro's main loop never waits for a page.

## As its site has it

The other way (`v`, `weblook.go`): `Page.Markup` writes the tree out, and
`web/look` lays that out with
[onerender](../third_party/one/README.md), which reads the style sheets,
then draws a windowful, which becomes grays. Each element is written with
its number in the page (`data-hb`), so what's tapped there is found here:
links, `<details>` and scripts are the page's, in both ways.

- The sheets, fonts and pictures are got a few at a time, before the
  layout asks for them one by one (`web/host/parts.go`). It waits 15 s
  for sheets, 5 for pictures, 4 for the rest; those that come later have it laid out
  again (`host.More`).
- A big page's windowful is shown early: its start, up to a little after
  the place wanted, is laid out by itself (`Page.MarkupTop`,
  `Server.early`), and the whole page after it. pkg.go.dev's `net/http`
  takes a quarter of the work so.
- A layout goes on when the page is shown as a book meanwhile, and is done
  before a change by a script has it done again; leaving the page stops it.
- In a window of another height (full screen, the bar) a long page is kept,
  and only what's fixed to the window moves (`Look.SetHeight`). Full screen
  it's as wide as in a frame for that (`webWin.siteArea`). Another width,
  or a short page, is laid out anew.
- Turns asked for while it's laid out are dropped, with a word; while a
  windowful is drawn, one waits (`turnsWaiting`).
- The next screenful starts with the line the last one cut, under the
  site's own bar if it has one that stays (`Look.Next`, `Look.Bar`). It's
  drawn ahead; the last four are kept.
- Going from one way to the other, or to another zoom, the place is the
  element at the top, and what that's in if it doesn't show there.
- Blurred shadows are hairlines, and nothing is animated.

On the PC a heavy page (GitHub, Wikipedia) takes a second or so to lay
out, and 10 to 50 ms a windowful; the Kobo is 15 to 20 times slower.

## The pages' process

A page is whatever its writer put in it: its layout may want more memory
than the Kobo has. So the pages live in `hellobro --web` (`web/host`,
`webhost.go`), started with the first browser window and let go with the
last, spoken to with net/rpc over its stdin and stdout. It's the first to
go when the Kobo runs out of memory (`oom_score_adj`), and nicer than the
terminals. It stops the pages' scripts at 420 MB, then what it's doing,
and ends itself at 520. When it's gone, the windows say so, and `r` gets
the page again.

What happens in a page without being asked (pictures came late, what its
scripts do) comes back as events (`host.Event`).

## Taps

A tap finds a `Link` in what was laid out, which stands for a node of the
tree (`Flow.Target`). `Page.Click` hands the node the tap, and from it
out to what it's in, as a click bubbles; what comes back is an `Action`:
go there, go to an anchor, the page changed, or why not. `<details>` is
the first thing to change a page: its `open` goes on or off in the tree,
and the flow is made again. The window keeps its place by the element
shown, not by a number, so what's added above doesn't move it.

A form's controls are the page's own too (`web/form.go`): a field's tap
comes back as a question (`Action.Ask`), typed on the window's line and put
in by `Page.Fill`; a button's as an address, with what's posted.

## Scripts

`web/script` runs them, for the sites they were let run for (`webjs.go`,
`web-scripts` in hellobro.json). The engine is
[sobek](https://github.com/grafana/sobek), goja with modules: all Go, so
it's in the static build and its tests run on the PC, and it can be
interrupted. It's an interpreter: on the PC React's own site takes it 0.8 s,
small pages some 10 ms, and the Kobo is ten times slower or more.

- **The DOM** is the page's tree (`web.Page`), which both ways of showing
  it read. What's called often is Go (`dom.go`: nodes, live lists,
  selectors by cascadia); the wide and shallow rest is `prelude.js`:
  events, fetch, styles, forms, history, storage, custom elements and
  shadows, observers, URL, Intl for English. It's run once for a page,
  which takes 6 ms on the PC. Where something is on the screen isn't known
  to it: all that shows is as wide as the window and a line high, and
  whatever waits to come into sight is in sight at once. A canvas takes
  drawing and shows nothing.
- **Code the engine doesn't know** (async generators, `super` in a private
  field) is written again by esbuild (`rewrite.go`), if it's there at all.
- **A loop for each page** (`script.go`): one goroutine, a turn at a time
  (a script, a timer, an answer, a tap), with the page's lock held, so
  nothing shows half a change. Scripts go in a browser's order: plain,
  deferred and modules, then async. Their code is got and compiled aside.
- **What changed is told together**, 0.4 s after the last change, 2 s after
  the first. If nothing that shows is new, the window isn't drawn. A page
  with hardly a word in it waits for its scripts (8 s at most) before it
  shows, and so does one to be laid out as its site has it, as that's dear.
- **History**: `pushState` and places in the page are steps of the
  window's way back, and going back there is `popstate` (`host.Event.N`,
  `Host.Back`). Where a page would take you by itself before it's been
  tapped replaces it, five times at most.
- **Limits**: a turn 20 s, all of them 60 since the page came or was
  tapped, timers for 20 s after that, six requests at once. Too long or too
  much memory, and the page's scripts end; the page stays, links and all.

What a script may have: its page, the web as a browser gives it (`ask.go`:
other sites' answers only if they allow it, cookies that aren't its own to
read kept from it), and what it stores, up to 5 MB a site, while the
browser's open. Never the Kobo's files, unless it's a page of the Kobo's
own, and never the home network from a page that isn't on it. What it says
isn't in the log, as that's copied about: `HELLOBRO_WEB_CONSOLE=1` puts it
there, `:console` shows it.

To try a site on the PC there's the harness, or `web/host` from a small
program. What's known not to work: pages in pages (iframes; with them half
of Acid3, which comes to 49 of 100), IndexedDB, canvas, workers, WebSockets,
scripts over 8 MB (Bluesky's), and GitHub's pages are too much memory.

To come, maybe: tables in columns, SVGs in a book's way, PDFs opened in the
reader, pages kept to read offline, files sent.
