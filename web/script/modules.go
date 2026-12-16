package script

// Modules (<script type=module>, import, import()). They're got whole, with
// all they import, before any of them runs, as the engine wants them there.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/grafana/sobek"
)

type module struct {
	ready chan struct{}
	rec   *sobek.SourceTextModuleRecord
	needs []*module
	err   error
}

// modMu is for s.mods, s.urls and s.maps, which goroutines getting modules
// share with the loop.
var modMu sync.Mutex

// importMap reads an <script type=importmap>: names, and where they are.
func (s *Scripts) importMap(src string) {
	var m struct{ Imports map[string]string }
	if err := json.Unmarshal([]byte(src), &m); err != nil {
		s.say("error", "the import map: "+err.Error())
		return
	}
	modMu.Lock()
	defer modMu.Unlock()
	for k, v := range m.Imports {
		if _, ok := s.maps[k]; !ok {
			s.maps[k] = v
		}
	}
}

// find is where a module named name is, imported by the one at from.
func (s *Scripts) find(name string, from *url.URL) (*url.URL, error) {
	modMu.Lock()
	to, ok := s.maps[name]
	if !ok {
		best := ""
		for k, v := range s.maps {
			if strings.HasSuffix(k, "/") && strings.HasPrefix(name, k) && len(k) > len(best) {
				best, to, ok = k, v+name[len(k):], true
			}
		}
	}
	modMu.Unlock()
	if ok {
		return s.pg.Base().Parse(to)
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../") {
		return from.Parse(name)
	}
	if u, err := url.Parse(name); err == nil && u.Scheme != "" {
		return u, nil
	}
	return nil, fmt.Errorf("no module named %q", name)
}

// loadModule gets the module at u and all that it and its own import.
func (s *Scripts) loadModule(u *url.URL) error { return s.whole(s.module(u)) }

// module starts getting the module at u, if it isn't yet.
func (s *Scripts) module(u *url.URL) *module {
	modMu.Lock()
	defer modMu.Unlock()
	if m := s.mods[u.String()]; m != nil {
		return m
	}
	m := &module{ready: make(chan struct{})}
	s.mods[u.String()] = m
	go func() {
		defer close(m.ready)
		src, err := s.code(u)
		if err == nil {
			err = s.readModule(m, u, src)
		}
		m.err = err
	}()
	return m
}

// readModule parses m, and starts getting what it imports.
func (s *Scripts) readModule(m *module, u *url.URL, src string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: %v", u, r)
		}
	}()
	rec, err := parseModule(u.String(), src, s.resolve)
	if err != nil {
		return err
	}
	modMu.Lock()
	m.rec = rec
	s.urls[rec] = u
	modMu.Unlock()
	for _, name := range rec.RequestedModules() {
		to, err := s.find(name, u)
		if err != nil {
			return err
		}
		m.needs = append(m.needs, s.module(to))
	}
	return nil
}

// whole waits for m, and for all it needs: some may need each other.
func (s *Scripts) whole(m *module) error {
	seen := map[*module]bool{m: true}
	for todo := []*module{m}; len(todo) > 0; todo = todo[1:] {
		select {
		case <-todo[0].ready:
		case <-s.ctx.Done():
			return s.ctx.Err()
		}
		if todo[0].err != nil {
			return todo[0].err
		}
		for _, n := range todo[0].needs {
			if !seen[n] {
				seen[n] = true
				todo = append(todo, n)
			}
		}
	}
	return nil
}

// resolve is the engine's, linking: all of them are here.
func (s *Scripts) resolve(by any, name string) (sobek.ModuleRecord, error) {
	u, err := s.find(name, s.from(by))
	if err != nil {
		return nil, err
	}
	modMu.Lock()
	defer modMu.Unlock()
	m := s.mods[u.String()]
	if m == nil || m.rec == nil {
		return nil, fmt.Errorf("%s isn't here", u)
	}
	return m.rec, nil
}

// from is the address of a script or module.
func (s *Scripts) from(by any) *url.URL {
	modMu.Lock()
	defer modMu.Unlock()
	if u := s.urls[by]; u != nil {
		return u
	}
	return s.pg.Base()
}

// inlineModule is a module that's in the page.
func (s *Scripts) inlineModule(p *pageScript) error {
	modMu.Lock()
	u := *s.pg.Base()
	u.Fragment = fmt.Sprintf("module-%d", len(s.mods)) // a name of its own
	m := &module{ready: make(chan struct{})}
	s.mods[u.String()] = m
	modMu.Unlock()
	p.src = nil
	p.body = u.String()
	s.pg.Lock()
	src := text(p.n)
	s.pg.Unlock()
	m.err = s.readModule(m, &u, src)
	close(m.ready)
	return s.whole(m)
}

func (s *Scripts) runModule(p *pageScript) {
	key := p.body
	if p.src != nil {
		key = p.src.String()
	}
	modMu.Lock()
	m := s.mods[key]
	modMu.Unlock()
	if m == nil || m.rec == nil {
		return
	}
	if err := m.rec.Link(); err != nil {
		s.say("error", plain(err))
		return
	}
	s.settle(s.vm.CyclicModuleRecordEvaluate(m.rec, s.resolve))
}

// settle says what went wrong, if it did, once pr is done.
func (s *Scripts) settle(pr *sobek.Promise) {
	if pr.State() == sobek.PromiseStateRejected {
		if err, ok := pr.Result().Export().(error); ok {
			s.check(err)
			return
		}
		s.say("error", errText(pr.Result()))
	}
}

func errText(v sobek.Value) string {
	if o, ok := v.(*sobek.Object); ok {
		if st := o.Get("stack"); st != nil && !sobek.IsUndefined(st) && st.String() != "" {
			return st.String()
		}
	}
	return v.String()
}

// thrown is err as a script may catch it, and write on it.
func (s *Scripts) thrown(err error) sobek.Value {
	var e *sobek.Exception
	if errors.As(err, &e) {
		return e.Value()
	}
	return s.vm.NewTypeError(err.Error())
}

// hostModules gives the engine import() and import.meta.
func (s *Scripts) hostModules() {
	s.vm.SetImportModuleDynamically(func(by any, name sobek.Value, want any) {
		u, err := s.find(name.String(), s.from(by))
		if err != nil {
			s.vm.FinishLoadingImportModule(by, name, want, nil, s.vm.NewTypeError(err.Error()))
			return
		}
		s.await(1)
		go func() {
			err := s.loadModule(u)
			s.add(func() {
				defer s.await(-1)
				// The promise's own steps run when the engine is left next.
				f, _ := sobek.AssertFunction(s.vm.ToValue(func(sobek.FunctionCall) sobek.Value {
					if err != nil {
						s.vm.FinishLoadingImportModule(by, name, want, nil, s.vm.NewTypeError(err.Error()))
						return nil
					}
					modMu.Lock()
					m := s.mods[u.String()]
					modMu.Unlock()
					if lerr := m.rec.Link(); lerr != nil {
						s.vm.FinishLoadingImportModule(by, name, want, nil, s.thrown(lerr))
						return nil
					}
					s.vm.FinishLoadingImportModule(by, name, want, m.rec, nil)
					return nil
				}))
				s.call(f)
			})
		}()
	})
	s.vm.SetFinalImportMeta(func(o *sobek.Object, m sobek.ModuleRecord) {
		o.Set("url", s.from(m).String())
		o.Set("resolve", func(name string) (string, error) {
			u, err := s.find(name, s.from(m))
			if err != nil {
				return "", err
			}
			return u.String(), nil
		})
	})
}
