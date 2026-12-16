# The browser, inside

How to use it is in [usage.md](usage.md#browser). This is how it's made,
and where scripts will go.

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

3 and 4 are done aside, and so is a tap: hellobro's main loop never waits
for a page. What panics in a page's work is an error (`webSafe`), not the
end of hellobro.

A tap finds a `Link` in what was laid out, which stands for a node of the
tree (`Flow.Target`). `Page.Click` hands the node the tap, and from it
out to what it's in, as a click bubbles; what comes back is an `Action`:
go there, go to an anchor, the page changed, or why not. `<details>` is
the first thing to change a page: its `open` goes on or off in the tree,
and the flow is made again. The window keeps its place by the element
shown, not by a number, so what's added above doesn't move it.

## Scripts, later

They're left in the tree, and nothing runs them yet. What's there for
them already: the tree kept live, taps as clicks on nodes, pages made
again after a change, the place kept, all of it off the main loop. What's
to be made:

- **An engine.** [goja](https://github.com/dop251/goja) looks right: it's
  all Go (no cgo, so it stays in the static build and its tests run on
  the PC), and can be interrupted. Tried on its own, it takes classes,
  async, generators and `?.`. It's an interpreter, so slow: a loop of
  300,000 steps took 0.14 s on the PC, 3 s under qemu-arm. It has no
  modules: they'd be bundled first.
- **The DOM** for it, over `html.Node`: `querySelector`, `textContent`,
  `classList`, `createElement`, `addEventListener`, and a `fetch` through
  the page's `Client`. A little of it opens most documentation; the big
  frameworks want nearly all.
- **A loop for each page**: one goroutine that owns its tree and runs its
  scripts, timers and clicks in turn, in place of `Page.mu`. It tells the
  window when the tree changed by itself, not only after a tap.
- **Changes gathered** before the screen hears of them, as the pictures
  are now (`webSettle`): e-ink can't follow an animation.
- **Limits**: a time for each script (goja's `Interrupt`), a switch for
  each site, off at first. hellobro is root on the Kobo: a script gets the
  page and the web, never a file (`Page.resolve`), nor another site's
  answers.
- `scripting` in `page.go` to true then, for `<noscript>`.

Before that, or beside it: tables in columns, forms, SVGs, PDFs opened in
the reader, pages kept to read offline.
