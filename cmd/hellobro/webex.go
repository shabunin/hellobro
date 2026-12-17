package main

// The browser's ":" commands (excmd.go), and its keys' sheet. An address
// typed on the line as it is goes there too.

import (
	"errors"
	"fmt"

	"hellobro/book"
	"hellobro/web"
)

func (w *webWin) exCmds(a *bro) []exCmd {
	return []exCmd{
		{"open o", "address, or words", "go to an address, or look for the words", func(arg string) error {
			w.getTyped(a, arg)
			return nil
		}},
		{"page p", "N or N%", "go to page N of it, or that far in", func(arg string) error {
			n, pct, err := exNumber(arg)
			if err != nil {
				return err
			}
			if w.asSite() {
				if !pct {
					return errors.New("how far in: 40%")
				}
				w.lookPart(a, n)
				return nil
			}
			if pct {
				n = 1 + n*len(w.pages)/100
			}
			if len(w.pages) == 0 || w.laying != nil || n < 1 {
				return fmt.Errorf("a page from 1 to %d", len(w.pages))
			}
			w.turn(a, (min(n, len(w.pages))-1-w.page)/w.step())
			return nil
		}},
		{"find / f", "word", "the next place with the word; :/ alone, the next again", func(arg string) error { return w.find(a, arg) }},
		{"back b", "", "the page before", func(string) error { w.back(a, -1); return nil }},
		{"forward fw", "", "and on again", func(string) error { w.back(a, 1); return nil }},
		{"reload r", "", "get the page again; stop getting one", func(string) error { w.reload(a); return nil }},
		{"site look", "", "the page as its site has it, or as a book", func(string) error { w.flipSite(a); return nil }},
		{"scripts js", "all, none", "run this site's scripts, or not (all: every site's)", func(arg string) error { return w.exScripts(a, arg) }},
		{"console", "", "what the page's scripts said", func(string) error { return w.exConsole(a) }},
		{"zoom", "percent", "its size, as its site has it: 75 to 300", func(arg string) error {
			n, _, err := exNumber(arg)
			if err != nil || n < webZooms[0] || n > webZooms[len(webZooms)-1] {
				return fmt.Errorf("a zoom from %d to %d", webZooms[0], webZooms[len(webZooms)-1])
			}
			a.setWebZoom(n)
			return nil
		}},
		{"whole menus", "", "the whole page, its menus too, or only its text", func(string) error { w.flipWhole(a); return nil }},
		{"home", "", "the start page", func(string) error { w.get(a, webHome, webPush); return nil }},
		{"copy", "", "copy the address", func(string) error { a.copyText(w.addr(), ""); return nil }},
		{"size", "px", "the text's size", func(arg string) error {
			n, _, err := exNumber(arg)
			if err != nil || n < bookPxMin || n > bookPxMax {
				return fmt.Errorf("a size from %d to %d", bookPxMin, bookPxMax)
			}
			a.setWebPx(n)
			return nil
		}},
		{"tab t tabopen", "address, or words", "open it in a tab beside", func(arg string) error { w.openTab(a, web.Address(arg)); return nil }},
		{"new", "address, or words", "open it in another window", func(arg string) error { a.openWeb(web.Address(arg)); return nil }},
		{"forget", "", "forget the pages seen, the sites' cookies and what they stored", func(string) error {
			a.mem.WebSeen = nil
			if h := a.web.host; h != nil {
				h.Forget()
			}
			a.Notify("forgotten")
			return a.mem.save()
		}},
		{"quit q close", "", "close the window", func(string) error { a.closeWin(w); return nil }},
		{"help h", "", "this list", nil},
	}
}

func (w *webWin) exOpen(a *bro, text string) {
	if w.gone {
		return
	}
	w.ex = &exLine{text: text}
	a.vkAsk(true)
	w.draw(a)
}

// exDo runs the line typed, or goes to it, if it's no command but an
// address.
func (w *webWin) exDo(a *bro, line string) {
	cmds := w.exCmds(a)
	if _, _, err := exFind(cmds, line); err != nil && web.LooksLikeAddress(line) {
		w.getTyped(a, line)
		return
	}
	a.exRun(cmds, line, func(text string) { w.exOpen(a, text) })
}

// find goes to the next place with word in it ("": the word before).
func (w *webWin) find(a *bro, word string) error {
	if w.asSite() {
		return w.lookFind(a, word)
	}
	if w.flow == nil || len(w.pages) == 0 || w.laying != nil {
		return errors.New("no page to look in")
	}
	from := w.pages[w.page].Start
	from.Off-- // the page's first word too
	if word == "" {
		if w.found == "" {
			return errors.New(":/ what?")
		}
		word, from = w.found, w.foundAt
	}
	at, ok := w.flow.Find(from, word)
	if !ok {
		return errors.New(word + ": not on this page")
	}
	w.found, w.foundAt = word, at
	w.goTo(at)
	w.needPics(a)
	w.draw(a)
	a.Notify(fmt.Sprintf("%s is on page %d (:/ the next)", word, book.PageAt(w.pages, at)+1))
	return nil
}

// webKeys are the browser's keys, for its sheet.
var webKeys = [][2]string{
	{"f", "follow a link: type the letters on it"},
	{"F", "the same, in a tab beside"},
	{"Y  y", "copy a link's address, by its letters; the page's"},
	{"o  Ctrl+L", "an address, or words to look for"},
	{"t", "the same, in a tab beside"},
	{"e", "the address shown, to change"},
	{"gt  gT", "the next tab, the one before"},
	{"Space → ↓ PgDn  j l n", "the next screenful"},
	{"← ↑ PgUp  h k p", "the one before"},
	{"Home gg  End G", "the page's start, its end"},
	{"Tab  Shift+Tab", "the next link, the one before"},
	{"Enter", "follow it"},
	{"Backspace  H  Alt+←", "back"},
	{"L  Alt+→", "forward"},
	{"r", "get it again; stop"},
	{"v", "the page as its site has it, or as a book"},
	{"s", "run the site's scripts, or not"},
	{"m", "the whole page, its menus too; or not"},
	{"/", "look for a word on the page"},
	{"+  −", "the text bigger, smaller"},
	{"q", "the start page"},
	{":", "a command (below)"},
	{"?", "this sheet"},
}
