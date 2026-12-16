// The wide part of what a browser gives a page's scripts: events, fetch,
// styles, storage and the rest, over what's done in Go ($: dom.go). It's
// run once for each page, before its own scripts. What has no meaning on
// e-ink (where things are on the screen, animations) answers in a way that
// lets a script go on.
(function ($, window) {
'use strict';
if (!Symbol.asyncIterator) Object.defineProperty(Symbol, 'asyncIterator', { value: Symbol.for('Symbol.asyncIterator') });
const hide = (o, k, v) => Object.defineProperty(o, k, { value: v, writable: true, configurable: true, enumerable: false });
const give = (o, props) => { // methods and accessors, as a class would have them
	const d = Object.getOwnPropertyDescriptors(props);
	for (const k of Reflect.ownKeys(d)) d[k].enumerable = typeof k === 'string';
	Object.defineProperties(o, d);
};
const noop = () => {};
const report = e => {
	const msg = e && e.stack ? String(e.stack) : String(e);
	$.say('error', msg);
	if (typeof window.onerror === 'function') try { window.onerror(String(e), $.here(), 0, 0, e); } catch (_) {}
};

// --- events ---

const LISTENERS = Symbol('listeners'), HANDLERS = Symbol('handlers');

class Event {
	constructor(type, init) {
		init = init || {};
		this.type = String(type);
		this.bubbles = !!init.bubbles;
		this.cancelable = !!init.cancelable;
		this.composed = !!init.composed;
		this.defaultPrevented = false;
		this.target = this.currentTarget = null;
		this.eventPhase = 0;
		this.isTrusted = false;
		this.timeStamp = $.now();
		hide(this, '_stop', 0);
		hide(this, '_path', []);
		hide(this, '_passive', false);
	}
	get srcElement() { return this.target; }
	get returnValue() { return !this.defaultPrevented; }
	set returnValue(v) { if (!v) this.preventDefault(); }
	get cancelBubble() { return this._stop > 0; }
	set cancelBubble(v) { if (v) this.stopPropagation(); }
	composedPath() { return this._path.slice(); }
	stopPropagation() { this._stop = Math.max(this._stop, 1); }
	stopImmediatePropagation() { this._stop = 2; }
	preventDefault() { if (this.cancelable && !this._passive) this.defaultPrevented = true; }
	initEvent(type, bubbles, cancelable) { this.type = type; this.bubbles = !!bubbles; this.cancelable = !!cancelable; }
}
for (const [k, v] of [['NONE', 0], ['CAPTURING_PHASE', 1], ['AT_TARGET', 2], ['BUBBLING_PHASE', 3]]) Event[k] = Event.prototype[k] = v;

// The kinds that only carry more: name, what they're made of, what they have.
const kinds = {
	CustomEvent: [Event, { detail: null }],
	UIEvent: [Event, { view: null, detail: 0, which: 0 }],
	MouseEvent: ['UIEvent', { screenX: 0, screenY: 0, clientX: 0, clientY: 0, pageX: 0, pageY: 0, offsetX: 0, offsetY: 0, x: 0, y: 0, movementX: 0, movementY: 0, ctrlKey: false, shiftKey: false, altKey: false, metaKey: false, button: 0, buttons: 0, relatedTarget: null }],
	PointerEvent: ['MouseEvent', { pointerId: 1, pointerType: 'mouse', isPrimary: true, width: 1, height: 1, pressure: 0.5 }],
	WheelEvent: ['MouseEvent', { deltaX: 0, deltaY: 0, deltaZ: 0, deltaMode: 0 }],
	DragEvent: ['MouseEvent', { dataTransfer: null }],
	TouchEvent: ['UIEvent', { touches: [], targetTouches: [], changedTouches: [] }],
	KeyboardEvent: ['UIEvent', { key: '', code: '', keyCode: 0, charCode: 0, location: 0, repeat: false, isComposing: false, ctrlKey: false, shiftKey: false, altKey: false, metaKey: false }],
	InputEvent: ['UIEvent', { data: null, inputType: '', isComposing: false }],
	FocusEvent: ['UIEvent', { relatedTarget: null }],
	CompositionEvent: ['UIEvent', { data: '' }],
	SubmitEvent: [Event, { submitter: null }],
	PopStateEvent: [Event, { state: null }],
	HashChangeEvent: [Event, { oldURL: '', newURL: '' }],
	PageTransitionEvent: [Event, { persisted: false }],
	MessageEvent: [Event, { data: null, origin: '', lastEventId: '', source: null, ports: [] }],
	ErrorEvent: [Event, { message: '', filename: '', lineno: 0, colno: 0, error: null }],
	PromiseRejectionEvent: [Event, { promise: null, reason: undefined }],
	ProgressEvent: [Event, { lengthComputable: false, loaded: 0, total: 0 }],
	StorageEvent: [Event, { key: null, oldValue: null, newValue: null, url: '', storageArea: null }],
	AnimationEvent: [Event, { animationName: '', elapsedTime: 0 }],
	TransitionEvent: [Event, { propertyName: '', elapsedTime: 0 }],
	MediaQueryListEvent: [Event, { matches: false, media: '' }],
	BeforeUnloadEvent: [Event, {}], CloseEvent: [Event, { code: 1006, reason: '', wasClean: false }], ToggleEvent: [Event, { oldState: '', newState: '' }],
	ClipboardEvent: [Event, { clipboardData: null }],
};
const events = { Event };
for (const name in kinds) {
	const [up, has] = kinds[name], Up = typeof up === 'string' ? events[up] : up;
	const C = { [name]: class extends Up {
		constructor(type, init) {
			super(type, init);
			init = init || {};
			for (const k in has) this[k] = init[k] === undefined ? has[k] : init[k];
		}
	} }[name];
	events[name] = C;
}
events.CustomEvent.prototype.initCustomEvent = function (t, b, c, d) { this.initEvent(t, b, c); this.detail = d; };
events.KeyboardEvent.prototype.getModifierState = events.MouseEvent.prototype.getModifierState = () => false;

// The body's on… of these are the window's: <body onload="…">.
const windows = new Set('afterprint beforeprint beforeunload blur error focus hashchange load message offline online pagehide pageshow popstate resize scroll storage unload'.split(' '));
// A form, for with: its fields by their names too.
const fieldsOf = form => new Proxy(form, {
	has: (t, k) => typeof k === 'string' && (k in t || t[k] !== undefined),
	get: (t, k) => { const v = typeof k === 'string' ? t[k] : undefined; return typeof v === 'function' ? v.bind(t) : v; },
});
const lent = (o, type) => windows.has(type) && o !== window && o === doc.body;
const handler = (o, type) => { // on…, as a property, or an attribute
	if (lent(o, type)) o = window;
	const h = o[HANDLERS];
	if (h && type in h && !h[type].src) return h[type].f;
	const el = o === window ? windows.has(type) && doc.body : o;
	const src = el && el instanceof Element && el.getAttribute('on' + type);
	if (!src) return null;
	if (h && h[type] && h[type].src === src) return h[type].f;
	let f = null; // what's the element's, its form's and the document's goes by its bare name there
	try {
		if (o === window) f = new Function('event', src);
		else {
			const g = new Function('form', 'event', 'with (document) with (form) with (this) {' + src + '\n}');
			f = function (e) { return g.call(this, this.form ? fieldsOf(this.form) : {}, e); };
		}
	} catch (e) { report(e); }
	if (!h) hide(o, HANDLERS, {});
	o[HANDLERS][type] = { f, src };
	return f;
};

const hear = (o, e, phase) => {
	e.currentTarget = o;
	e.eventPhase = phase;
	if (phase !== 1) { // most were there before any listener
		const f = lent(o, e.type) ? null : handler(o, e.type);
		if (typeof f === 'function') try {
			if (f.call(o, e) === false) e.preventDefault();
		} catch (err) { report(err); }
		if (e._stop === 2) return;
	}
	const all = o[LISTENERS] && o[LISTENERS].get(e.type);
	if (all) for (const l of all.slice()) {
		if (l.gone || (phase === 1 ? !l.capture : phase === 3 && l.capture)) continue;
		if (l.once) drop(o, e.type, l);
		e._passive = l.passive;
		try {
			if (typeof l.f === 'function') l.f.call(o, e);
			else if (l.f && typeof l.f.handleEvent === 'function') l.f.handleEvent(e);
		} catch (err) { report(err); }
		e._passive = false;
		if (e._stop === 2) return;
	}
};
const drop = (o, type, l) => {
	l.gone = true;
	const all = o[LISTENERS].get(type), i = all.indexOf(l);
	if (i >= 0) all.splice(i, 1);
};

class EventTarget {
	addEventListener(type, f, o) {
		const t = this || window;
		if (f == null) return;
		const opt = typeof o === 'object' && o ? o : { capture: !!o };
		if (opt.signal && opt.signal.aborted) return;
		if (!t[LISTENERS]) hide(t, LISTENERS, new Map());
		let all = t[LISTENERS].get(type);
		if (!all) t[LISTENERS].set(type, all = []);
		const capture = !!opt.capture;
		if (all.some(l => l.f === f && l.capture === capture)) return;
		const l = { f, capture, once: !!opt.once, passive: !!opt.passive, gone: false };
		all.push(l);
		if (opt.signal) opt.signal.addEventListener('abort', () => { if (!l.gone) drop(t, type, l); });
	}
	removeEventListener(type, f, o) {
		const t = this || window, all = t[LISTENERS] && t[LISTENERS].get(type);
		if (!all) return;
		const capture = typeof o === 'object' && o ? !!o.capture : !!o;
		const l = all.find(l => l.f === f && l.capture === capture);
		if (l) drop(t, type, l);
	}
	dispatchEvent(e) {
		const t = this || window;
		let path = [t];
		if (t instanceof Node) {
			path = $.path(t);
			if (path[path.length - 1] === doc && e.type !== 'load') path.push(window);
		}
		e.target = t;
		e._path = path;
		for (let i = path.length - 1; i > 0 && !e._stop; i--) hear(path[i], e, 1);
		if (!e._stop) hear(t, e, 2);
		if (e.bubbles) for (let i = 1; i < path.length && !e._stop; i++) hear(path[i], e, 3);
		e.eventPhase = 0;
		e.currentTarget = null;
		return !e.defaultPrevented;
	}
}
const trusted = (t, e) => { e.isTrusted = true; return t.dispatchEvent(e); };

const onNames = 'abort animationend beforeinput beforeunload blur cancel change click close contextmenu copy cut dblclick drag dragend dragenter dragleave dragover dragstart drop error focus focusin focusout hashchange input invalid keydown keypress keyup load loadend loadstart message mousedown mouseenter mouseleave mousemove mouseout mouseover mouseup offline online pagehide pageshow paste pointercancel pointerdown pointerenter pointerleave pointermove pointerout pointerover pointerup popstate progress readystatechange reset resize scroll select submit timeout toggle touchcancel touchend touchmove touchstart transitionend unload wheel'.split(' ');
const ons = (o, names) => {
	for (const n of names) Object.defineProperty(o, 'on' + n, {
		get() { return handler(this || window, n); },
		set(f) { const t = !this || lent(this, n) ? window : this; if (!t[HANDLERS]) hide(t, HANDLERS, {}); t[HANDLERS][n] = { f: typeof f === 'function' || f && typeof f === 'object' ? f : null }; },
		enumerable: true, configurable: true,
	});
};

// --- the nodes' classes ---

const bare = Symbol('bare');
const illegal = () => { throw new TypeError('Illegal constructor'); };
class Node extends EventTarget { constructor() { super(); if (new.target !== undefined) illegal(); } }
for (const [i, k] of [[1, 'ELEMENT_NODE'], [2, 'ATTRIBUTE_NODE'], [3, 'TEXT_NODE'], [4, 'CDATA_SECTION_NODE'], [7, 'PROCESSING_INSTRUCTION_NODE'], [8, 'COMMENT_NODE'], [9, 'DOCUMENT_NODE'], [10, 'DOCUMENT_TYPE_NODE'], [11, 'DOCUMENT_FRAGMENT_NODE'],
	[1, 'DOCUMENT_POSITION_DISCONNECTED'], [2, 'DOCUMENT_POSITION_PRECEDING'], [4, 'DOCUMENT_POSITION_FOLLOWING'], [8, 'DOCUMENT_POSITION_CONTAINS'], [16, 'DOCUMENT_POSITION_CONTAINED_BY'], [32, 'DOCUMENT_POSITION_IMPLEMENTATION_SPECIFIC']])
	Node[k] = Node.prototype[k] = i;

// A class with its nodes made by make, for new Text('x').
const sub = (name, Up, make) => {
	const C = { [name]: function (...a) {
		if (!new.target || !make) illegal();
		const o = make(...a);
		if (new.target !== C) Object.setPrototypeOf(o, new.target.prototype);
		return o;
	} }[name];
	Object.setPrototypeOf(C, Up);
	C.prototype = Object.create(Up.prototype, { constructor: { value: C, writable: true, configurable: true }, [Symbol.toStringTag]: { value: name, configurable: true } });
	return C;
};
const str = v => v === undefined ? '' : String(v);
const CharacterData = sub('CharacterData', Node);
const Text = sub('Text', CharacterData, t => $.text(str(t)));
const Comment = sub('Comment', CharacterData, t => $.comment(str(t)));
const DocumentType = sub('DocumentType', Node);
const DocumentFragment = sub('DocumentFragment', Node, () => $.fragment());
const ShadowRoot = sub('ShadowRoot', DocumentFragment);
const Document = sub('Document', Node);
const HTMLDocument = sub('HTMLDocument', Document);
const Element = sub('Element', Node);
const SVGElement = sub('SVGElement', Element);
const SVGSVGElement = sub('SVGSVGElement', SVGElement);
const MathMLElement = sub('MathMLElement', Element);

// new X(), of a custom element: the node it's the class of, or a new one.
const upgrading = [];
const HTMLElement = sub('HTMLElement', Element, noop);
{
	const proto = HTMLElement.prototype;
	const C = function HTMLElement() {
		if (!new.target) illegal();
		const tag = names.get(new.target);
		if (!tag) illegal();
		const up = upgrading[upgrading.length - 1];
		if (up && up.C === new.target && up.el) { const el = up.el; up.el = null; return el; }
		const el = $.element(tag, '');
		hide(el, UP, true);
		Object.setPrototypeOf(el, new.target.prototype);
		return el;
	};
	Object.setPrototypeOf(C, Element);
	C.prototype = proto;
	hide(proto, 'constructor', C);
	var HTMLElementC = C;
}
const tags = {
	a: 'Anchor', area: 'Area', audio: 'Audio', base: 'Base', body: 'Body', br: 'BR', button: 'Button', canvas: 'Canvas', data: 'Data', datalist: 'DataList', details: 'Details', dialog: 'Dialog', div: 'Div', dl: 'DList', embed: 'Embed', fieldset: 'FieldSet', form: 'Form',
	h1: 'Heading', h2: 'Heading', h3: 'Heading', h4: 'Heading', h5: 'Heading', h6: 'Heading', head: 'Head', hr: 'HR', html: 'Html', iframe: 'IFrame', img: 'Image', input: 'Input', label: 'Label', legend: 'Legend', li: 'LI', link: 'Link', map: 'Map', meta: 'Meta', meter: 'Meter',
	object: 'Object', ol: 'OList', optgroup: 'OptGroup', option: 'Option', output: 'Output', p: 'Paragraph', picture: 'Picture', pre: 'Pre', progress: 'Progress', q: 'Quote', blockquote: 'Quote', script: 'Script', select: 'Select', slot: 'Slot', source: 'Source', span: 'Span', style: 'Style',
	table: 'Table', caption: 'TableCaption', td: 'TableCell', th: 'TableCell', col: 'TableCol', colgroup: 'TableCol', tr: 'TableRow', tbody: 'TableSection', thead: 'TableSection', tfoot: 'TableSection', template: 'Template', textarea: 'TextArea', time: 'Time', title: 'Title', track: 'Track', ul: 'UList', video: 'Video',
};
const classes = { HTMLMediaElement: sub('HTMLMediaElement', HTMLElementC) };
for (const t in tags) {
	const n = 'HTML' + tags[t] + 'Element';
	if (!classes[n]) classes[n] = sub(n, t === 'audio' || t === 'video' ? classes.HTMLMediaElement : HTMLElementC);
}
classes.HTMLUnknownElement = sub('HTMLUnknownElement', HTMLElementC);
const classOf = t => classes['HTML' + tags[t] + 'Element'];

class NodeList { constructor() { illegal(); } item(i) { return this[i] || null; } }
class HTMLCollection { constructor() { illegal(); } item(i) { return this[i] || null; } namedItem(n) { for (const e of Array.from(this)) if (e.id === n || e.getAttribute('name') === n) return e; return null; } }
for (const k of ['forEach', 'entries', 'keys', 'values']) NodeList.prototype[k] = Array.prototype[k];
NodeList.prototype[Symbol.iterator] = HTMLCollection.prototype[Symbol.iterator] = Array.prototype.values;

class DOMException extends Error {
	constructor(message, name) { super(message); hide(this, 'name', name || 'Error'); }
	get code() { const n = codes[this.name]; return n ? DOMException[n] : 0; }
}
const codes = {};
'INDEX_SIZE_ERR DOMSTRING_SIZE_ERR HIERARCHY_REQUEST_ERR WRONG_DOCUMENT_ERR INVALID_CHARACTER_ERR NO_DATA_ALLOWED_ERR NO_MODIFICATION_ALLOWED_ERR NOT_FOUND_ERR NOT_SUPPORTED_ERR INUSE_ATTRIBUTE_ERR INVALID_STATE_ERR SYNTAX_ERR INVALID_MODIFICATION_ERR NAMESPACE_ERR INVALID_ACCESS_ERR VALIDATION_ERR TYPE_MISMATCH_ERR SECURITY_ERR NETWORK_ERR ABORT_ERR URL_MISMATCH_ERR QUOTA_EXCEEDED_ERR TIMEOUT_ERR INVALID_NODE_TYPE_ERR DATA_CLONE_ERR'.split(' ').forEach((n, i) => {
	DOMException[n] = DOMException.prototype[n] = i + 1;
	codes[n.slice(0, -4).toLowerCase().replace(/(?:^|_)(.)/g, (_, c) => c.toUpperCase()).replace('Inuse', 'InUse').replace(/^Url/, 'URL') + 'Error'] = n;
});
Object.assign(window, { Node, NodeList, HTMLCollection, DOMException });

// What Go calls.
$.install({ Node: Node.prototype, CharacterData: CharacterData.prototype, Element: Element.prototype, Document: Document.prototype, DocumentFragment: DocumentFragment.prototype }, {
	proto(kind, name, ns) {
		switch (kind) {
		case 1:
			if (ns === 'svg') return (name === 'svg' ? SVGSVGElement : SVGElement).prototype;
			if (ns === 'math') return MathMLElement.prototype;
			return (classOf(name) || (name.includes('-') ? HTMLElementC : /^(abbr|address|article|aside|b|bdi|bdo|cite|code|dd|dfn|dt|em|figcaption|figure|footer|header|hgroup|i|kbd|main|mark|menu|nav|noscript|rp|rt|ruby|s|samp|search|section|small|strong|sub|summary|sup|u|var|wbr|center|tt|font|big|strike)$/.test(name) ? HTMLElementC : classes.HTMLUnknownElement)).prototype;
		case 3: return Text.prototype;
		case 8: return Comment.prototype;
		case 9: return HTMLDocument.prototype;
		case 10: return DocumentType.prototype;
		case 12: return ShadowRoot.prototype; // a fragment, but for that
		}
		return DocumentFragment.prototype;
	},
	fire(t, type) {
		trusted(t, new Event(type, { bubbles: type === 'DOMContentLoaded' }));
	},
	click(t) { // a tap: true if it was taken
		const at = { bubbles: true, cancelable: true, composed: true, view: window, detail: 1 };
		trusted(t, new events.PointerEvent('pointerdown', at));
		trusted(t, new events.MouseEvent('mousedown', at));
		focus(t.closest('a[href],button,input,select,textarea,[tabindex],[contenteditable]'));
		trusted(t, new events.PointerEvent('pointerup', at));
		trusted(t, new events.MouseEvent('mouseup', at));
		return !press(t, at);
	},
	fill(t, v, send) { // typed, and Enter
		focus(t);
		if (t.localName === 'input') Object.getOwnPropertyDescriptor(P('input'), 'value').set.call(t, v); // past what a framework put over it
		trusted(t, new events.InputEvent('input', { bubbles: true, composed: true, data: v, inputType: 'insertText' }));
		trusted(t, new Event('change', { bubbles: true }));
		if (t.localName !== 'input') return;
		const enter = { key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true, cancelable: true, composed: true, view: window };
		const on = trusted(t, new events.KeyboardEvent('keydown', enter)) && trusted(t, new events.KeyboardEvent('keypress', enter));
		trusted(t, new events.KeyboardEvent('keyup', enter));
		if (on && send && t.form) t.form.requestSubmit();
	},
	hash: u => toHash(u), travel: n => travel(n),
	record(type, target, name, oldValue, addedNodes, removedNodes, previousSibling, nextSibling) {
		for (const o of observers) o._see({ type, target, attributeName: name || null, attributeNamespace: null, oldValue, addedNodes, removedNodes, previousSibling, nextSibling });
	},
	connected(el, on) {
		if (on) upgrade(el);
		const f = el[UP] && (on ? el.connectedCallback : el.disconnectedCallback);
		if (typeof f === 'function') try { f.call(el); } catch (e) { report(e); }
	},
	attr(el, name, old, now) {
		if (!el[UP] || typeof el.attributeChangedCallback !== 'function') return;
		const seen = el.constructor.observedAttributes;
		if (seen && Array.from(seen).includes(name)) try { el.attributeChangedCallback(name, old, now, null); } catch (e) { report(e); }
	},
});
const doc = $.document();

// press is a click, with what inputs do of one: true if it goes on to what
// the page does by itself.
const press = (t, at) => {
	const box = t.closest('input[type=checkbox],input[type=radio],label');
	let inp = box;
	if (box && box.localName === 'label') {
		const to = box.htmlFor ? doc.getElementById(box.htmlFor) : box.querySelector('input,select,textarea,button');
		inp = null;
		if (to && !to.contains(t)) {
			if (!trusted(t, new events.PointerEvent('click', at))) return false;
			to.click();
			return false;
		}
	}
	if (!inp || inp.disabled || inp.type !== 'checkbox' && inp.type !== 'radio') {
		if (!trusted(t, new events.PointerEvent('click', at))) return false;
		const b = t.closest('button,input[type=submit],input[type=image],input[type=reset]');
		if (!b || b.disabled || !b.form || b.type === 'button') return true;
		if (b.type === 'reset') b.form.reset(); else b.form.requestSubmit(b);
		return false;
	}
	const was = inp.checked, group = inp.type === 'radio' && inp.name ? Array.from(doc.querySelectorAll('input[type=radio]')).filter(o => o !== inp && o.name === inp.name && o.form === inp.form && o.checked) : [];
	inp.checked = inp.type === 'radio' || !was;
	if (!trusted(t, new events.PointerEvent('click', at))) {
		inp.checked = was;
		for (const o of group) o.checked = true;
		return false;
	}
	if (inp.checked !== was) {
		trusted(inp, new events.InputEvent('input', { bubbles: true }));
		trusted(inp, new Event('change', { bubbles: true }));
	}
	return false;
};

let focused = null;
const focus = el => {
	if (el === focused) return;
	const was = focused;
	focused = el || null;
	if (was) { trusted(was, new events.FocusEvent('blur')); trusted(was, new events.FocusEvent('focusout', { bubbles: true })); }
	if (el) { trusted(el, new events.FocusEvent('focus')); trusted(el, new events.FocusEvent('focusin', { bubbles: true })); }
};

// --- custom elements ---

const UP = Symbol('upgraded');
const defs = new Map(), names = new Map(), waiting = new Map();
const upgrade = el => {
	const C = defs.get(el.localName);
	if (!C || el[UP]) return;
	hide(el, UP, true);
	Object.setPrototypeOf(el, C.prototype);
	upgrading.push({ C, el });
	try { new C(); } catch (e) { report(e); } finally { upgrading.pop(); }
	const seen = C.observedAttributes;
	if (seen && typeof el.attributeChangedCallback === 'function') for (const k of Array.from(seen)) {
		const v = el.getAttribute(k);
		if (v !== null) try { el.attributeChangedCallback(k, null, v, null); } catch (e) { report(e); }
	}
};
const customElements = {
	define(name, C) {
		if (defs.has(name)) throw new DOMException(`'${name}' is defined already`, 'NotSupportedError');
		defs.set(name, C);
		names.set(C, name);
		for (const el of doc.querySelectorAll(name)) {
			upgrade(el);
			if (typeof el.connectedCallback === 'function') try { el.connectedCallback(); } catch (e) { report(e); }
		}
		if (waiting.has(name)) { waiting.get(name).go(C); waiting.delete(name); }
	},
	get: name => defs.get(name),
	getName: C => names.get(C) || null,
	upgrade(root) { if (root instanceof Element) upgrade(root); for (const el of root.querySelectorAll('*')) upgrade(el); },
	whenDefined(name) {
		if (defs.has(name)) return Promise.resolve(defs.get(name));
		if (!waiting.has(name)) { let go; const p = new Promise(r => { go = r; }); waiting.set(name, { p, go }); }
		return waiting.get(name).p;
	},
};

// --- elements, what's round them ---

class DOMTokenList {
	constructor(el, attr) { hide(this, '_el', el); hide(this, '_attr', attr); }
	get value() { return this._el.getAttribute(this._attr) || ''; }
	set value(v) { this._el.setAttribute(this._attr, v); }
	_all() { return Array.from(new Set(this.value.split(/\s+/).filter(Boolean))); }
	get length() { return this._all().length; }
	item(i) { return this._all()[i] || null; }
	contains(t) { return this._all().includes(String(t)); }
	_set(l) { const v = l.join(' '); if (v !== this.value || !l.length && this._el.hasAttribute(this._attr)) this.value = v; }
	add(...ts) { const l = this._all(), n = l.length; for (const t of ts) if (!l.includes(String(t))) l.push(String(t)); if (l.length !== n) this._set(l); }
	remove(...ts) { const l = this._all(), m = l.filter(x => !ts.some(t => String(t) === x)); if (m.length !== l.length) this._set(m); }
	toggle(t, force) {
		const has = this.contains(t), on = force === undefined ? !has : !!force;
		if (on && !has) this.add(t); else if (!on && has) this.remove(t);
		return on;
	}
	replace(a, b) { const l = this._all(), i = l.indexOf(a); if (i < 0) return false; l[i] = b; this._set(l); return true; }
	supports() { return true; }
	forEach(f, self) { this._all().forEach((t, i) => f.call(self, t, i, this)); }
	entries() { return this._all().entries(); }
	keys() { return this._all().keys(); }
	values() { return this._all().values(); }
	[Symbol.iterator]() { return this._all().values(); }
	toString() { return this.value; }
}

const dash = k => k.startsWith('--') ? k : k === 'cssFloat' ? 'float' : k.replace(/[A-Z]/g, c => '-' + c.toLowerCase()).replace(/^(webkit|moz|ms)-/, '-$1-');
const readStyle = s => { // "a: b; c: url(x;y)" in order
	const m = new Map();
	let at = 0, depth = 0, quote = '';
	const take = end => {
		const d = s.slice(at, end), i = d.indexOf(':');
		at = end + 1;
		if (i > 0) { const k = d.slice(0, i).trim(), v = d.slice(i + 1).trim(); if (k && v) m.set(k.startsWith('--') ? k : k.toLowerCase(), v); }
	};
	for (let i = 0; i < s.length; i++) {
		const c = s[i];
		if (quote) { if (c === quote) quote = ''; } else if (c === '"' || c === "'") quote = c;
		else if (c === '(') depth++; else if (c === ')') depth--; else if (c === ';' && depth <= 0) take(i);
	}
	take(s.length);
	return m;
};
class CSSStyleDeclaration {
	constructor(get, set) { hide(this, '_get', get); hide(this, '_set', set); hide(this, '_src', null); hide(this, '_map', null); }
	_all() { const s = this._get(); if (s !== this._src) { this._src = s; this._map = readStyle(s); } return this._map; }
	_write() { this._src = null; this._set(Array.from(this._map, ([k, v]) => k + ': ' + v + ';').join(' ')); }
	get cssText() { return this._get(); }
	set cssText(v) { this._set(String(v)); }
	get length() { return this._all().size; }
	item(i) { return Array.from(this._all().keys())[i] || ''; }
	getPropertyValue(k) { return (this._all().get(k.startsWith('--') ? k : k.toLowerCase()) || '').replace(/\s*!important$/i, ''); }
	getPropertyPriority(k) { return /!important$/i.test(this._all().get(k) || '') ? 'important' : ''; }
	setProperty(k, v, prio) {
		const m = this._all();
		v = v === null || v === undefined ? '' : String(v).trim();
		if (v === '') { if (!m.delete(k)) return; } else { if (prio) v += ' !important'; if (m.get(k) === v) return; m.set(k, v); }
		this._write();
	}
	removeProperty(k) { const v = this.getPropertyValue(k); this.setProperty(k, ''); return v; }
	[Symbol.iterator]() { return this._all().keys(); }
}
const styled = {
	get(t, k) {
		if (typeof k !== 'string' || k in t) return Reflect.get(t, k, t);
		if (/^\d+$/.test(k)) return t.item(+k);
		return t.getPropertyValue(dash(k));
	},
	set(t, k, v) { if (typeof k === 'string' && !(k in t)) t.setProperty(dash(k), v); else Reflect.set(t, k, v, t); return true; },
	has(t, k) { return k in t || typeof k === 'string' && /^[a-z-]/i.test(k); },
};
const styleOf = (get, set) => new Proxy(new CSSStyleDeclaration(get, set), styled);

const attrName = k => 'data-' + k.replace(/[A-Z]/g, c => '-' + c.toLowerCase());
const dataNames = el => el.getAttributeNames().filter(k => k.startsWith('data-')).map(k => k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase()));
const dataset = {
	get(el, k) { if (typeof k !== 'string') return undefined; const v = el._el.getAttribute(attrName(k)); return v === null ? undefined : v; },
	set(el, k, v) { el._el.setAttribute(attrName(k), v); return true; },
	has(el, k) { return typeof k === 'string' && el._el.hasAttribute(attrName(k)); },
	deleteProperty(el, k) { el._el.removeAttribute(attrName(k)); return true; },
	ownKeys(el) { return dataNames(el._el); },
	getOwnPropertyDescriptor(el, k) { return this.has(el, k) ? { value: this.get(el, k), writable: true, enumerable: true, configurable: true } : undefined; },
};

class Attr {
	constructor(el, name) { this.ownerElement = el; this.name = this.localName = this.nodeName = name; }
	get value() { return this.ownerElement.getAttribute(this.name); }
	set value(v) { this.ownerElement.setAttribute(this.name, v); }
	get nodeValue() { return this.value; }
	get textContent() { return this.value; }
	get nodeType() { return 2; }
	get specified() { return true; }
	get namespaceURI() { return null; }
}
const attributes = el => {
	const l = el.getAttributeNames().map(n => new Attr(el, n));
	for (const a of l) if (!(a.name in l)) hide(l, a.name, a);
	hide(l, 'item', i => l[i] || null);
	hide(l, 'getNamedItem', n => l.find(a => a.name === n) || null);
	hide(l, 'setNamedItem', a => el.setAttribute(a.name, a.value));
	hide(l, 'removeNamedItem', n => el.removeAttribute(n));
	return l;
};

const [WIDE, HIGH] = $.size();
class DOMRect {
	constructor(x = 0, y = 0, width = 0, height = 0) { Object.assign(this, { x, y, width, height }); }
	get left() { return this.x; } get top() { return this.y; } get right() { return this.x + this.width; } get bottom() { return this.y + this.height; }
	toJSON() { const { x, y, width, height, left, top, right, bottom } = this; return { x, y, width, height, left, top, right, bottom }; }
	static fromRect(r) { return new DOMRect(r.x, r.y, r.width, r.height); }
}
const shown = el => {
	if (!el.isConnected) return false;
	for (let e = el; e; e = e.parentElement) if (e.hidden || e.style.display === 'none') return false;
	return true;
};
const lazy = (o, k, make) => { const v = make(); hide(o, k, v); return v; };
const CLASSES = Symbol('classes'), STYLE = Symbol('style'), DATA = Symbol('data');
const common = {
	get classList() { return this[CLASSES] || lazy(this, CLASSES, () => new DOMTokenList(this, 'class')); },
	set classList(v) { this.className = v; },
	get style() { return this[STYLE] || lazy(this, STYLE, () => styleOf(() => this.getAttribute('style') || '', v => v ? this.setAttribute('style', v) : this.removeAttribute('style'))); },
	set style(v) { this.setAttribute('style', v); },
	get dataset() { return this[DATA] || lazy(this, DATA, () => new Proxy({ _el: this }, dataset)); },
	get attributes() { return attributes(this); },
	getAttributeNode(n) { return this.hasAttribute(n) ? new Attr(this, n) : null; },
	setAttributeNode(a) { this.setAttribute(a.name, a.value); },
	toggleAttribute(n, force) {
		const on = force === undefined ? !this.hasAttribute(n) : !!force;
		if (on) { if (!this.hasAttribute(n)) this.setAttribute(n, ''); } else this.removeAttribute(n);
		return on;
	},
	get prefix() { return null; },
	get slot() { return this.getAttribute('slot') || ''; }, set slot(v) { this.setAttribute('slot', v); },
	get part() { return new DOMTokenList(this, 'part'); },
	getElementsByTagNameNS(_, t) { return this.getElementsByTagName(t); },
	webkitMatchesSelector(q) { return this.matches(q); }, msMatchesSelector(q) { return this.matches(q); },
	// Where things are isn't known here: shown, as wide as the window, a line high.
	getBoundingClientRect() { return shown(this) ? new DOMRect(0, 0, WIDE, 20) : new DOMRect(); },
	getClientRects() { return shown(this) ? [new DOMRect(0, 0, WIDE, 20)] : []; },
	get clientWidth() { return shown(this) ? WIDE : 0; }, get clientHeight() { return this === doc.documentElement ? HIGH : shown(this) ? 20 : 0; },
	get scrollWidth() { return this.clientWidth; }, get scrollHeight() { return this.clientHeight; },
	get clientLeft() { return 0; }, get clientTop() { return 0; },
	get scrollTop() { return 0; }, set scrollTop(v) {}, get scrollLeft() { return 0; }, set scrollLeft(v) {},
	scroll: noop, scrollTo: noop, scrollBy: noop, scrollIntoView() {},
	animate() { return { finished: Promise.resolve(), cancel: noop, play: noop, pause: noop, finish: noop, addEventListener: noop, removeEventListener: noop, set onfinish(f) { if (f) setTimeout(f, 0); } }; },
	getAnimations: () => [],
	requestFullscreen: () => Promise.reject(new DOMException('no', 'NotAllowedError')),
	setPointerCapture: noop, releasePointerCapture: noop, hasPointerCapture: () => false,
	checkVisibility() { return shown(this); },
	attachShadow(init) {
		const had = $.shadow(this, false);
		if (had && had.mode) throw new DOMException('it has a shadow already', 'NotSupportedError');
		if (had) had.replaceChildren(); // it came with the page
		const r = $.shadow(this, true);
		hide(r, 'mode', init && init.mode || 'open');
		return r;
	},
	get shadowRoot() { const r = $.shadow(this, false); return r && r.mode !== 'closed' ? r : null; },
	get assignedSlot() { return null; },
};
give(Element.prototype, common);
give(ShadowRoot.prototype, {
	get host() { return $.host(this); },
	get activeElement() { return null; },
	get adoptedStyleSheets() { return this._sheets || []; },
	set adoptedStyleSheets(l) {
		hide(this, '_sheets', Array.from(l));
		for (const old of this._made || []) old.remove();
		hide(this, '_made', Array.from(l).reverse().map(s => { const st = doc.createElement('style'); st.textContent = s._text; this.prepend(st); return st; }));
	},
});
for (const n of ['addEventListener', 'removeEventListener', 'dispatchEvent']) Object.defineProperty(EventTarget.prototype, n, { enumerable: true });
ons(Element.prototype, onNames);
ons(Document.prototype, onNames);

// Attributes that are properties too.
const same = (o, names) => { for (const n of names.split(' ')) { const [p, a] = n.split('='); const k = a || p.toLowerCase(); Object.defineProperty(o, p, { get() { return this.getAttribute(k) || ''; }, set(v) { this.setAttribute(k, v); }, enumerable: true, configurable: true }); } };
const flag = (o, names) => { for (const n of names.split(' ')) { const k = n.toLowerCase(); Object.defineProperty(o, n, { get() { return this.hasAttribute(k); }, set(v) { this.toggleAttribute(k, !!v); }, enumerable: true, configurable: true }); } };
const num = (o, names, def) => { for (const n of names.split(' ')) { const k = n.toLowerCase(); Object.defineProperty(o, n, { get() { const v = parseInt(this.getAttribute(k), 10); return v === v ? v : def; }, set(v) { this.setAttribute(k, v); }, enumerable: true, configurable: true }); } };
const link = (o, names) => { for (const k of names.split(' ')) Object.defineProperty(o, k, { get() { const v = this.getAttribute(k.toLowerCase()); if (v === null) return ''; const u = parse(v, $.base()); return u ? whole(u) : v; }, set(v) { this.setAttribute(k.toLowerCase(), v); }, enumerable: true, configurable: true }); };
const H = HTMLElementC.prototype, P = t => classOf(t).prototype;
same(H, 'title lang dir accessKey nonce role ariaLabel=aria-label ariaHidden=aria-hidden ariaExpanded=aria-expanded ariaSelected=aria-selected ariaCurrent=aria-current enterKeyHint inputMode');
flag(H, 'hidden autofocus inert');
give(H, {
	get tabIndex() { const v = parseInt(this.getAttribute('tabindex'), 10); return v === v ? v : this.matches('a[href],button,input,select,textarea') ? 0 : -1; }, set tabIndex(v) { this.setAttribute('tabindex', v); },
	get innerText() { return this.textContent; }, set innerText(v) { this.textContent = v; },
	get outerText() { return this.textContent; },
	get offsetWidth() { return this.clientWidth; }, get offsetHeight() { return this.clientHeight; }, get offsetTop() { return 0; }, get offsetLeft() { return 0; },
	get offsetParent() { return shown(this) && this !== doc.body ? doc.body : null; },
	get isContentEditable() { const v = this.getAttribute('contenteditable'); return v === '' || v === 'true'; },
	get contentEditable() { return this.getAttribute('contenteditable') || 'inherit'; }, set contentEditable(v) { this.setAttribute('contenteditable', v); },
	get draggable() { return this.getAttribute('draggable') === 'true'; }, set draggable(v) { this.setAttribute('draggable', !!v); },
	get spellcheck() { return false; }, set spellcheck(v) {},
	get translate() { return true; }, set translate(v) {},
	click() { const at = { bubbles: true, cancelable: true, composed: true, view: window, detail: 1 }; if (!this.disabled && press(this, at)) byItself(this); },
	focus() { focus(this); }, blur() { if (focused === this) focus(null); },
	attachInternals() { return { setFormValue: noop, setValidity: noop, states: new Set(), form: null, shadowRoot: this.shadowRoot, checkValidity: () => true, reportValidity: () => true }; },
	showPopover() { this.setAttribute('open', ''); }, hidePopover() { this.removeAttribute('open'); }, togglePopover() { this.toggleAttribute('open'); },
});
give(SVGElement.prototype, { focus: noop, blur: noop, get ownerSVGElement() { return this.closest('svg'); }, getBBox() { return new DOMRect(0, 0, 0, 0); }, getTotalLength: () => 0, getComputedTextLength: () => 0, getScreenCTM: () => null,
	get tabIndex() { return -1; }, set tabIndex(v) {} });

// byItself is what a click script makes does, if nothing stopped it.
const byItself = el => {
	const a = el.closest('a[href],summary');
	if (!a) return;
	if (a.localName === 'a') $.go(a.getAttribute('href'));
	else { const d = a.parentElement; if (d && d.localName === 'details') d.toggleAttribute('open'); }
};

same(P('a'), 'target rel type download hreflang name text=data-none ping referrerPolicy'); link(P('a'), 'href');
Object.defineProperty(P('a'), 'text', { get() { return this.textContent; }, set(v) { this.textContent = v; }, configurable: true });
for (const C of ['a', 'area']) {
	const part = (k, f, set) => Object.defineProperty(P(C), k, { get() { const u = parse(this.getAttribute('href') || '', $.base()); return u ? f(u) : k === 'protocol' ? ':' : ''; }, set(v) { const u = new URL(this.href); u[k] = v; this.href = u.href; }, enumerable: true, configurable: true });
	for (const k of ['protocol', 'hostname', 'port', 'pathname', 'search', 'hash', 'username', 'password']) part(k, u => u[PARTS.indexOf(k)]);
	part('host', u => u[3] + (u[4] && ':' + u[4])); part('origin', u => originOf(u));
	P(C).toString = function () { return this.href; };
	P(C).relList = undefined;
	Object.defineProperty(P(C), 'relList', { get() { return new DOMTokenList(this, 'rel'); }, configurable: true });
}
link(P('area'), 'href'); same(P('area'), 'alt target rel');
same(P('img'), 'alt srcset sizes loading decoding crossOrigin useMap referrerPolicy fetchPriority'); link(P('img'), 'src currentSrc'); num(P('img'), 'width height', 0);
give(P('img'), { get complete() { return true; }, get naturalWidth() { return this.width || 1; }, get naturalHeight() { return this.height || 1; }, get currentSrc() { return this.src; }, decode: () => Promise.resolve() });
same(P('script'), 'type charset crossOrigin integrity referrerPolicy'); link(P('script'), 'src'); flag(P('script'), 'async defer noModule');
Object.defineProperty(P('script'), 'text', { get() { return this.textContent; }, set(v) { this.textContent = v; }, configurable: true });
classes.HTMLScriptElement.supports = t => t === 'classic' || t === 'module' || t === 'importmap';
same(P('link'), 'rel type media as crossOrigin integrity sizes'); link(P('link'), 'href'); flag(P('link'), 'disabled');
Object.defineProperty(P('link'), 'relList', { get() { return new DOMTokenList(this, 'rel'); }, configurable: true });
give(P('link'), { get sheet() { return new CSSStyleSheet(); } });
same(P('style'), 'type media'); flag(P('style'), 'disabled');
give(P('style'), { get sheet() { return this._sheet || (hide(this, '_sheet', new CSSStyleSheet()), this._sheet._of(this), this._sheet); } });
same(P('meta'), 'name content httpEquiv=http-equiv charset media');
same(P('iframe'), 'name srcdoc allow loading width height'); link(P('iframe'), 'src');
give(P('iframe'), { get contentWindow() { return null; }, get contentDocument() { return null; } });
same(P('source'), 'type srcset sizes media'); link(P('source'), 'src');
same(P('form'), 'name target method enctype acceptCharset=accept-charset autocomplete'); link(P('form'), 'action'); flag(P('form'), 'noValidate');
same(P('label'), 'htmlFor=for'); num(P('td'), 'colSpan rowSpan', 1); same(P('td'), 'headers scope'); num(P('ol'), 'start', 1); num(P('li'), 'value', 0); flag(P('ol'), 'reversed');
same(P('time'), 'dateTime'); flag(P('details'), 'open'); same(P('details'), 'name'); same(P('slot'), 'name'); same(P('output'), 'name value'); same(P('map'), 'name');
give(P('slot'), { assignedNodes() { const r = this.getRootNode(), h = r.host; if (!h) return []; return Array.from(h.childNodes).filter(n => (n.slot || '') === this.name && n.nodeType !== 8); }, assignedElements() { return this.assignedNodes().filter(n => n.nodeType === 1); } });
give(P('template'), { get content() { return $.content(this); }, get innerHTML() { const d = doc.createElement('div'); d.append(this.content.cloneNode(true)); return d.innerHTML; }, set innerHTML(v) { this.content.replaceChildren($.parseIn(String(v), this)); } });
num(P('canvas'), 'width height', 300);
// Nothing drawn on a canvas shows, but what draws there goes on.
const CONTEXT = Symbol('context');
const context = canvas => new Proxy({
	canvas, font: '10px sans-serif', fillStyle: '#000000', strokeStyle: '#000000', globalAlpha: 1, lineWidth: 1, textAlign: 'start', textBaseline: 'alphabetic',
	measureText(s) { const px = parseFloat((/([\d.]+)px/.exec(this.font) || [])[1]) || 10, w = String(s).length * px / 2; return { width: w, actualBoundingBoxLeft: 0, actualBoundingBoxRight: w, actualBoundingBoxAscent: px * 0.8, actualBoundingBoxDescent: px * 0.2, fontBoundingBoxAscent: px * 0.8, fontBoundingBoxDescent: px * 0.2 }; },
	getImageData(x, y, width, height) { return this.createImageData(width, height); },
	createImageData(width, height) { if (typeof width === 'object') ({ width, height } = width); if (width * height > 4e6) throw new RangeError('too big'); return { width, height, data: new Uint8ClampedArray(width * height * 4) }; },
	createLinearGradient: () => ({ addColorStop: noop }), createRadialGradient: () => ({ addColorStop: noop }), createConicGradient: () => ({ addColorStop: noop }), createPattern: () => ({ setTransform: noop }),
	getLineDash: () => [], isPointInPath: () => false, isPointInStroke: () => false, getTransform: () => ({ a: 1, b: 0, c: 0, d: 1, e: 0, f: 0 }),
}, { get: (t, k) => k in t || typeof k !== 'string' ? t[k] : /^[a-z]/.test(k) && !/^(then|filter|direction|letterSpacing|shadow.*|line.*|miterLimit|global.*|image.*|font.*|text.*)$/.test(k) || k === 'lineTo' ? noop : undefined });
give(P('canvas'), { getContext(k) { return k === '2d' ? this[CONTEXT] || lazy(this, CONTEXT, () => context(this)) : null; }, toDataURL: () => 'data:,', toBlob(f) { f(null); } });
flag(classes.HTMLMediaElement.prototype, 'autoplay loop controls muted'); link(classes.HTMLMediaElement.prototype, 'src'); same(classes.HTMLMediaElement.prototype, 'preload poster');
give(classes.HTMLMediaElement.prototype, { play: () => Promise.reject(new DOMException('nothing plays here', 'NotSupportedError')), pause: noop, load: noop, canPlayType: () => '', get paused() { return true; }, get currentTime() { return 0; }, set currentTime(v) {}, get duration() { return NaN; }, get readyState() { return 0; } });
flag(P('dialog'), 'open');
give(P('dialog'), { show() { this.open = true; }, showModal() { this.open = true; }, close(v) { if (!this.open) return; this.open = false; if (v !== undefined) this.returnValue = v; trusted(this, new Event('close')); } });
give(P('table'), { get rows() { return this.querySelectorAll('tr'); }, get tBodies() { return this.querySelectorAll('tbody'); }, get tHead() { return this.querySelector('thead'); },
	insertRow(i = -1) { const b = this.querySelector('tbody') || this.appendChild(doc.createElement('tbody')), r = doc.createElement('tr'); b.insertBefore(r, i < 0 ? null : b.children[i] || null); return r; } });
give(P('tr'), { get cells() { return this.children; }, insertCell(i = -1) { const c = doc.createElement('td'); this.insertBefore(c, i < 0 ? null : this.children[i] || null); return c; }, get rowIndex() { const t = this.closest('table'); return t ? Array.from(t.rows).indexOf(this) : -1; } });

// Forms.
const fields = 'input,select,textarea,button,output,fieldset';
for (const t of ['input', 'select', 'textarea', 'button', 'fieldset', 'option', 'output', 'label', 'legend', 'object']) Object.defineProperty(P(t), 'form', { get() { const id = this.getAttribute('form'); return id ? doc.getElementById(id) : this.closest('form'); }, enumerable: true, configurable: true });
for (const t of ['input', 'select', 'textarea', 'button', 'fieldset']) {
	same(P(t), 'name'); flag(P(t), 'disabled required readOnly multiple');
	give(P(t), { checkValidity: () => true, reportValidity: () => true, setCustomValidity: noop, get willValidate() { return true; }, get validity() { return { valid: true, valueMissing: false, typeMismatch: false }; }, get validationMessage() { return ''; },
		get labels() { const l = this.closest('label'); return Array.from(this.id ? doc.querySelectorAll(`label[for="${this.id}"]`) : []).concat(l ? [l] : []); } });
}
same(P('input'), 'placeholder pattern min max step accept autocomplete alt formAction defaultValue=value list'); link(P('input'), 'src'); num(P('input'), 'size', 20); num(P('input'), 'maxLength minLength', -1);
flag(P('input'), 'defaultChecked'); Object.defineProperty(P('input'), 'defaultChecked', { get() { return this.hasAttribute('checked'); }, set(v) { this.toggleAttribute('checked', !!v); }, configurable: true });
flag(P('input'), 'checked');
const pick = { get selectionStart() { return this.value.length; }, set selectionStart(v) {}, get selectionEnd() { return this.value.length; }, set selectionEnd(v) {}, select: noop, setSelectionRange: noop, setRangeText: noop };
give(P('input'), { ...{}, get type() { return (this.getAttribute('type') || 'text').toLowerCase(); }, set type(v) { this.setAttribute('type', v); },
	get value() { const v = this.getAttribute('value'); return v === null ? this.type === 'checkbox' || this.type === 'radio' ? 'on' : '' : v; }, set value(v) { this.setAttribute('value', v === null ? '' : v); },
	get valueAsNumber() { return parseFloat(this.value); }, get files() { return []; }, get indeterminate() { return false; }, set indeterminate(v) {}, showPicker: noop, stepUp: noop, stepDown: noop });
Object.defineProperties(P('input'), Object.getOwnPropertyDescriptors(pick));
same(P('textarea'), 'placeholder wrap autocomplete'); num(P('textarea'), 'rows cols', 20); num(P('textarea'), 'maxLength', -1);
give(P('textarea'), { get type() { return 'textarea'; }, get value() { return this.textContent; }, set value(v) { this.textContent = v; }, get defaultValue() { return this.textContent; }, set defaultValue(v) { this.textContent = v; }, get textLength() { return this.value.length; } });
Object.defineProperties(P('textarea'), Object.getOwnPropertyDescriptors(pick));
give(P('button'), { get type() { return (this.getAttribute('type') || 'submit').toLowerCase(); }, set type(v) { this.setAttribute('type', v); } }); same(P('button'), 'value formAction');
flag(P('option'), 'disabled'); same(P('optgroup'), 'label'); flag(P('optgroup'), 'disabled');
give(P('option'), { get value() { const v = this.getAttribute('value'); return v === null ? this.text : v; }, set value(v) { this.setAttribute('value', v); }, get text() { return this.textContent.trim().replace(/\s+/g, ' '); }, set text(v) { this.textContent = v; }, get label() { return this.getAttribute('label') || this.text; }, set label(v) { this.setAttribute('label', v); },
	get selected() { const s = this.closest('select'); return s && !s.multiple ? s.options[s.selectedIndex] === this : this.hasAttribute('selected'); }, set selected(v) { const s = this.closest('select'); if (v && s && !s.multiple) for (const o of s.options) if (o !== this) o.removeAttribute('selected'); this.toggleAttribute('selected', !!v); },
	get defaultSelected() { return this.hasAttribute('selected'); }, set defaultSelected(v) { this.toggleAttribute('selected', !!v); }, get index() { const s = this.closest('select'); return s ? Array.from(s.options).indexOf(this) : 0; } });
give(P('select'), { get type() { return this.multiple ? 'select-multiple' : 'select-one'; }, get options() { const l = this.querySelectorAll('option'); hide(l, 'add', (o, b) => this.add(o, b)); return l; }, get length() { return this.options.length; },
	get selectedIndex() { const l = Array.from(this.options); let i = -1; l.forEach((o, k) => { if (o.hasAttribute('selected')) i = k; }); return i < 0 && !this.multiple && l.length ? Math.max(0, l.findIndex(o => !o.hasAttribute('disabled'))) : i; },
	set selectedIndex(n) { Array.from(this.options).forEach((o, k) => o.toggleAttribute('selected', k === n)); },
	get selectedOptions() { return Array.from(this.options).filter(o => o.selected); },
	get value() { const o = this.options[this.selectedIndex]; return o ? o.value : ''; }, set value(v) { const l = Array.from(this.options), i = l.findIndex(o => o.value === String(v)); l.forEach((o, k) => o.toggleAttribute('selected', k === i)); },
	add(o, b) { this.insertBefore(o, typeof b === 'number' ? this.options[b] || null : b || null); }, item(i) { return this.options[i] || null; } });
give(P('form'), {
	get elements() { const l = Array.from(this.id ? doc.querySelectorAll(fields) : this.querySelectorAll(fields)).filter(e => e.form === this); for (const e of l) { const n = e.name || e.id; if (n && !(n in l)) hide(l, n, e); } hide(l, 'namedItem', n => l[n] || null); hide(l, 'item', i => l[i] || null); return l; },
	get length() { return this.elements.length; },
	submit() { send(this); },
	requestSubmit(by) { if (trusted(this, new events.SubmitEvent('submit', { bubbles: true, cancelable: true, submitter: by || null }))) send(this, by); },
	reset() { trusted(this, new Event('reset', { bubbles: true, cancelable: true })); },
	checkValidity: () => true, reportValidity: () => true,
	[Symbol.iterator]() { return this.elements.values(); },
});
const send = (f, by) => $.send(f, by);
class FormData {
	constructor(f, by) {
		hide(this, '_l', []);
		if (f) for (const e of f.elements) {
			if (!e.name || e.disabled || e.localName === 'fieldset' || e.localName === 'output') continue;
			if (e.localName === 'button' || /^(submit|button|reset|image)$/.test(e.type)) { if (e === by) this.append(e.name, e.value); continue; }
			if ((e.type === 'checkbox' || e.type === 'radio') && !e.checked || e.type === 'file') continue;
			if (e.localName === 'select') for (const o of e.selectedOptions) this.append(e.name, o.value); else this.append(e.name, e.value);
		}
	}
	append(k, v) { this._l.push([String(k), v instanceof Blob ? v : String(v)]); }
	delete(k) { this._l = this._l.filter(p => p[0] !== k); }
	get(k) { const p = this._l.find(p => p[0] === k); return p ? p[1] : null; }
	getAll(k) { return this._l.filter(p => p[0] === k).map(p => p[1]); }
	has(k) { return this._l.some(p => p[0] === k); }
	set(k, v) { this.delete(k); this.append(k, v); }
	forEach(f, self) { for (const [k, v] of this._l) f.call(self, v, k, this); }
	entries() { return this._l.map(p => p.slice()).values(); } keys() { return this._l.map(p => p[0]).values(); } values() { return this._l.map(p => p[1]).values(); }
	[Symbol.iterator]() { return this.entries(); }
}

// --- text, and the document ---

give(CharacterData.prototype, {
	get length() { return this.data.length; }, appendData(s) { this.data += s; }, deleteData(i, n) { const d = this.data; this.data = d.slice(0, i) + d.slice(i + n); }, insertData(i, s) { const d = this.data; this.data = d.slice(0, i) + s + d.slice(i); },
	replaceData(i, n, s) { const d = this.data; this.data = d.slice(0, i) + s + d.slice(i + n); }, substringData(i, n) { return this.data.substr(i, n); },
});
give(Text.prototype, { get wholeText() { return this.data; }, splitText(i) { const t = $.text(this.data.slice(i)); this.data = this.data.slice(0, i); if (this.parentNode) this.parentNode.insertBefore(t, this.nextSibling); return t; } });
give(DocumentType.prototype, { get name() { return this.nodeName; }, get publicId() { return ''; }, get systemId() { return ''; } });

const svgNS = 'http://www.w3.org/2000/svg', mathNS = 'http://www.w3.org/1998/Math/MathML';
const make = name => {
	if (!/^[a-zA-Z_:][^\s\/>]*$/.test(name)) throw new DOMException(`'${name}' isn't an element's name`, 'InvalidCharacterError');
	const el = $.element(name, '');
	if (defs.size && name.includes('-')) upgrade(el);
	return el;
};
give(Document.prototype, {
	createElement(name) { return make(String(name)); },
	createElementNS(ns, name) { name = String(name); const i = name.indexOf(':'); if (i >= 0) name = name.slice(i + 1); return ns === svgNS ? $.element(name, 'svg') : ns === mathNS ? $.element(name, 'math') : make(name); },
	createTextNode: t => $.text(String(t)), createComment: t => $.comment(String(t)), createDocumentFragment: () => $.fragment(),
	createEvent(kind) { const C = events[kind] || events[kind.replace(/s$/, '')] || Event; return new C(''); },
	createAttribute(n) { return { name: n, value: '' }; },
	createRange: () => new Range(), getSelection: () => selection,
	createTreeWalker: (root, what, filter) => new TreeWalker(root, what, filter), createNodeIterator: (root, what, filter) => new TreeWalker(root, what, filter, true),
	importNode: (n, deep) => n.cloneNode(deep), adoptNode(n) { if (n.parentNode) n.parentNode.removeChild(n); return n; },
	getElementsByName(n) { return this.querySelectorAll(`[name="${n}"]`); }, getElementsByTagNameNS(_, t) { return this.getElementsByTagName(t); },
	elementFromPoint: () => null, elementsFromPoint: () => [], hasFocus: () => true, execCommand: () => false, queryCommandSupported: () => false,
	open() { return this; }, close: noop, write(...s) { $.write(s.join('')); }, writeln(...s) { $.write(s.join('') + '\n'); },
	get title() { const t = this.querySelector('title'); return t ? t.textContent.trim().replace(/\s+/g, ' ') : ''; }, set title(v) { let t = this.querySelector('title'); if (!t && this.head) t = this.head.appendChild(this.createElement('title')); if (t) t.textContent = v; },
	get cookie() { return $.cookie(); }, set cookie(v) { $.setCookie(String(v)); },
	get readyState() { return window.__ready || 'loading'; }, get currentScript() { return $.script(); }, get activeElement() { return focused && focused.isConnected ? focused : this.body; },
	get defaultView() { return this === doc ? window : null; }, get location() { return location; }, set location(v) { $.go(String(v)); },
	get URL() { return $.here(); }, get documentURI() { return $.here(); }, get baseURI() { return $.base(); }, get domain() { return location.hostname; }, get referrer() { return ''; }, get lastModified() { return ''; },
	get characterSet() { return 'UTF-8'; }, get charset() { return 'UTF-8'; }, get inputEncoding() { return 'UTF-8'; }, get contentType() { return 'text/html'; }, get compatMode() { return 'CSS1Compat'; }, get doctype() { const t = this.firstChild; return t && t.nodeType === 10 ? t : null; },
	get hidden() { return false; }, get visibilityState() { return 'visible'; }, get fullscreenElement() { return null; }, get fullscreenEnabled() { return false; }, get designMode() { return 'off'; }, get dir() { return this.documentElement.dir; }, get scrollingElement() { return this.documentElement; },
	get scripts() { return this.getElementsByTagName('script'); }, get links() { return this.querySelectorAll('a[href],area[href]'); }, get images() { return this.getElementsByTagName('img'); }, get forms() { return this.getElementsByTagName('form'); }, get anchors() { return this.querySelectorAll('a[name]'); },
	get styleSheets() { return []; }, get adoptedStyleSheets() { return this._sheets || []; }, set adoptedStyleSheets(l) { hide(this, '_sheets', Array.from(l)); for (const o of this._made || []) o.remove(); hide(this, '_made', Array.from(l).map(s => { const st = this.createElement('style'); st.textContent = s._text; this.head.appendChild(st); return st; })); },
	get fonts() { return { ready: Promise.resolve(), load: () => Promise.resolve([]), check: () => true, add: noop, addEventListener: noop, removeEventListener: noop, status: 'loaded', forEach: noop }; },
	get implementation() { return { createHTMLDocument: t => { const d = $.parse('<!doctype html><html><head></head><body></body></html>'); if (t !== undefined) d.title = t; return d; }, hasFeature: () => true, createDocument: () => $.parse('') }; },
	get timeline() { return { currentTime: $.now() }; }, startViewTransition(f) { const r = Promise.resolve().then(f); return { finished: r, ready: r, updateCallbackDone: r, skipTransition: noop }; },
});
for (const C of [Document, DocumentFragment]) Object.defineProperty(C.prototype, 'baseURI', { get() { return $.base(); }, configurable: true });
Object.defineProperty(Node.prototype, 'baseURI', { get() { return $.base(); }, configurable: true });

class CSSStyleSheet {
	constructor() { hide(this, '_text', ''); hide(this, '_rules', []); hide(this, '_el', null); }
	_of(el) { this._el = el; this._text = el.textContent; }
	_put() { this._text = this._rules.join('\n'); if (this._el) this._el.textContent = this._text; }
	replaceSync(t) { this._text = String(t); this._rules = [this._text]; if (this._el) this._el.textContent = t; }
	replace(t) { this.replaceSync(t); return Promise.resolve(this); }
	insertRule(r, i = 0) { if (!this._rules.length && this._text) { this._rules = [this._text]; i++; } this._rules.splice(i, 0, String(r)); this._put(); return i; }
	deleteRule(i) { this._rules.splice(i, 1); this._put(); }
	get cssRules() { return this._rules.map(cssText => ({ cssText, type: 1 })); } get rules() { return this.cssRules; }
}

const NodeFilter = { FILTER_ACCEPT: 1, FILTER_REJECT: 2, FILTER_SKIP: 3, SHOW_ALL: 0xFFFFFFFF, SHOW_ELEMENT: 1, SHOW_TEXT: 4, SHOW_COMMENT: 128 };
class TreeWalker {
	constructor(root, what = 0xFFFFFFFF, filter = null, flat = false) { this.root = this.currentNode = root; this.whatToShow = what; this.filter = filter; hide(this, '_flat', flat); hide(this, '_new', flat); }
	_ok(n) { if (!(this.whatToShow >>> 0 & 1 << n.nodeType - 1)) return 3; const f = this.filter; return !f ? 1 : typeof f === 'function' ? f(n) : f.acceptNode(n); }
	nextNode() {
		if (this._new) { this._new = false; if (this._ok(this.root) === 1) return this.root; }
		let n = this.currentNode, skip = false;
		for (;;) {
			let m = skip ? null : n.firstChild;
			while (!m) { if (n === this.root) return null; m = n.nextSibling; if (!m) { n = n.parentNode; if (!n) return null; } }
			n = m;
			const r = this._ok(n);
			if (r === 1) return this.currentNode = n;
			skip = r === 2 && !this._flat;
		}
	}
	previousNode() { let n = this.currentNode; while (n !== this.root) { let m = n.previousSibling; if (m) { while (m.lastChild) m = m.lastChild; n = m; } else n = n.parentNode; if (!n) return null; if (this._ok(n) === 1) return this.currentNode = n; } return null; }
	parentNode() { let n = this.currentNode; while (n && n !== this.root) { n = n.parentNode; if (n && this._ok(n) === 1) return this.currentNode = n; } return null; }
	firstChild() { for (let n = this.currentNode.firstChild; n; n = n.nextSibling) if (this._ok(n) === 1) return this.currentNode = n; return null; }
	lastChild() { for (let n = this.currentNode.lastChild; n; n = n.previousSibling) if (this._ok(n) === 1) return this.currentNode = n; return null; }
	nextSibling() { for (let n = this.currentNode.nextSibling; n; n = n.nextSibling) if (this._ok(n) === 1) return this.currentNode = n; return null; }
	previousSibling() { for (let n = this.currentNode.previousSibling; n; n = n.previousSibling) if (this._ok(n) === 1) return this.currentNode = n; return null; }
	detach() {}
}
class Range {
	constructor() { this.startContainer = this.endContainer = doc; this.startOffset = this.endOffset = 0; }
	get collapsed() { return this.startContainer === this.endContainer && this.startOffset === this.endOffset; }
	get commonAncestorContainer() { let n = this.startContainer; while (n && !n.contains(this.endContainer)) n = n.parentNode; return n; }
	setStart(n, o) { this.startContainer = n; this.startOffset = o; } setEnd(n, o) { this.endContainer = n; this.endOffset = o; }
	_at(n) { return Array.from(n.parentNode.childNodes).indexOf(n); }
	setStartBefore(n) { this.setStart(n.parentNode, this._at(n)); } setStartAfter(n) { this.setStart(n.parentNode, this._at(n) + 1); } setEndBefore(n) { this.setEnd(n.parentNode, this._at(n)); } setEndAfter(n) { this.setEnd(n.parentNode, this._at(n) + 1); }
	selectNode(n) { this.setStartBefore(n); this.setEndAfter(n); } selectNodeContents(n) { this.setStart(n, 0); this.setEnd(n, n.childNodes.length); }
	collapse(start) { if (start) this.setEnd(this.startContainer, this.startOffset); else this.setStart(this.endContainer, this.endOffset); }
	_nodes() { return this.startContainer === this.endContainer ? Array.from(this.startContainer.childNodes).slice(this.startOffset, this.endOffset) : []; }
	deleteContents() { for (const n of this._nodes()) n.remove(); this.endOffset = this.startOffset; }
	extractContents() { const f = $.fragment(); f.append(...this._nodes()); this.endOffset = this.startOffset; return f; }
	cloneContents() { const f = $.fragment(); f.append(...this._nodes().map(n => n.cloneNode(true))); return f; }
	insertNode(n) { this.startContainer.insertBefore(n, this.startContainer.childNodes[this.startOffset] || null); }
	createContextualFragment(s) { const n = this.startContainer; return $.parseIn(String(s), n.nodeType === 1 ? n : doc.body); }
	cloneRange() { return Object.assign(new Range(), this); } detach() {} toString() { return this._nodes().map(n => n.textContent).join(''); }
	getBoundingClientRect() { return new DOMRect(); } getClientRects() { return []; }
}
const selection = { rangeCount: 0, isCollapsed: true, anchorNode: null, focusNode: null, type: 'None', toString: () => '', removeAllRanges: noop, addRange: noop, getRangeAt: () => new Range(), collapse: noop, empty: noop, selectAllChildren: noop };

// XPath, as far as one library asks: the elements with attributes named so.
class XPathEvaluator {
	createExpression(x) {
		const names = Array.from(String(x).matchAll(/starts-with\(name\(\),\s*["']([^"']+)/g), m => m[1]);
		return { evaluate(root) { const l = names.length ? Array.from(root.querySelectorAll('*')).filter(e => e.getAttributeNames().some(n => names.some(s => n.startsWith(s)))) : []; return { iterateNext: () => l.shift() || null, get snapshotLength() { return l.length; }, snapshotItem: i => l[i] || null, singleNodeValue: l[0] || null }; } };
	}
	evaluate(x, root) { return this.createExpression(x).evaluate(root); }
}

class DOMParser { parseFromString(s, t) { if (t === 'image/svg+xml') { const d = $.parse(''); d.body.innerHTML = s.replace(/^\s*<\?xml.*?\?>/, ''); d.documentElement.replaceWith(d.body.firstElementChild); return d; } return $.parse(String(s)); } }
class XMLSerializer { serializeToString(n) { return n.nodeType === 9 ? n.documentElement.outerHTML : n.outerHTML === undefined ? n.textContent : n.outerHTML; } }

// --- observers ---

const observers = new Set();
class MutationObserver {
	constructor(f) { hide(this, '_f', f); hide(this, '_on', []); hide(this, '_got', []); hide(this, '_due', false); }
	observe(n, o) {
		this._on = this._on.filter(x => x.n !== n);
		this._on.push({ n, sub: !!o.subtree, kids: !!o.childList, attrs: o.attributes === undefined ? !!(o.attributeFilter || o.attributeOldValue) : !!o.attributes, only: o.attributeFilter, text: !!o.characterData });
		if (!observers.has(this)) { observers.add(this); $.watch(1); }
	}
	disconnect() { this._on = []; this._got = []; if (observers.delete(this)) $.watch(-1); }
	takeRecords() { const g = this._got; this._got = []; return g; }
	_see(r) {
		if (!this._on.some(o => (r.type === 'childList' ? o.kids : r.type === 'attributes' ? o.attrs && (!o.only || o.only.includes(r.attributeName)) : o.text) && (o.n === r.target || o.sub && o.n.contains(r.target)))) return;
		this._got.push(r);
		if (this._due) return;
		this._due = true;
		queueMicrotask(() => { this._due = false; const g = this.takeRecords(); if (g.length) this._f(g, this); });
	}
}
// Everything is in sight, once: what's got only then is got.
const sees = entry => class {
	constructor(f) { hide(this, '_f', f); hide(this, '_s', new Set()); hide(this, '_new', []); }
	observe(el) {
		if (this._s.has(el)) return;
		this._s.add(el);
		if (this._new.push(el) === 1) setTimeout(() => { const l = this._new.filter(e => this._s.has(e)); this._new = []; if (l.length) this._f(l.map(entry), this); }, 0);
	}
	unobserve(el) { this._s.delete(el); } disconnect() { this._s.clear(); this._new = []; } takeRecords() { return []; }
};
const IntersectionObserver = sees(target => { const r = target.getBoundingClientRect(); return { target, isIntersecting: true, isVisible: true, intersectionRatio: 1, boundingClientRect: r, intersectionRect: r, rootBounds: new DOMRect(0, 0, WIDE, HIGH), time: $.now() }; });
const ResizeObserver = sees(target => { const r = target.getBoundingClientRect(), b = [{ inlineSize: r.width, blockSize: r.height }]; return { target, contentRect: r, borderBoxSize: b, contentBoxSize: b }; });
class PerformanceObserver { constructor() {} observe() {} disconnect() {} takeRecords() { return []; } }
PerformanceObserver.supportedEntryTypes = [];

// --- addresses ---

const PARTS = ['protocol', 'username', 'password', 'hostname', 'port', 'pathname', 'search', 'hash'];
const parse = (s, b) => $.url(String(s), b === undefined ? undefined : String(b));
const special = p => /^(https?|ftp|wss?|file):$/.test(p);
const originOf = p => special(p[0]) && p[0] !== 'file:' ? p[0] + '//' + p[3] + (p[4] && ':' + p[4]) : 'null';
const whole = p => p[0] + (special(p[0]) || p[3] ? '//' + (p[1] ? p[1] + (p[2] && ':' + p[2]) + '@' : '') + p[3] + (p[4] && ':' + p[4]) : '') + p[5] + p[6] + p[7];
class URL {
	constructor(s, b) {
		const p = parse(s, b);
		if (!p) throw new TypeError(`'${s}' isn't an address`);
		hide(this, '_p', Array.from(p));
		hide(this, '_q', null);
	}
	static canParse(s, b) { return !!parse(s, b); }
	static parse(s, b) { try { return new URL(s, b); } catch (_) { return null; } }
	static createObjectURL() { return 'blob:nothing'; } static revokeObjectURL() {}
	get href() { return whole(this._p); } set href(s) { const p = parse(s); if (!p) throw new TypeError('not an address'); this._p = Array.from(p); this._q = null; }
	get origin() { return originOf(this._p); }
	get host() { return this._p[3] + (this._p[4] && ':' + this._p[4]); } set host(v) { const [h, p] = String(v).split(':'); this._p[3] = h; this._p[4] = p || ''; }
	get searchParams() { if (!this._q) { this._q = new URLSearchParams(this._p[6]); hide(this._q, '_of', this); } return this._q; }
	toString() { return this.href; } toJSON() { return this.href; }
}
PARTS.forEach((k, i) => Object.defineProperty(URL.prototype, k, { get() { return this._p[i]; }, set(v) {
	v = String(v);
	if (k === 'search') { v = v && v !== '?' ? (v[0] === '?' ? v : '?' + v) : ''; this._q = null; }
	if (k === 'hash') v = v && v !== '#' ? (v[0] === '#' ? v : '#' + v) : '';
	if (k === 'pathname' && v[0] !== '/') v = '/' + v;
	if (k === 'protocol' && v.slice(-1) !== ':') v += ':';
	this._p[i] = v;
}, enumerable: true, configurable: true }));
const pct = s => encodeURIComponent(s).replace(/%20/g, '+').replace(/[!'()~]/g, c => '%' + c.charCodeAt(0).toString(16).toUpperCase());
const unpct = s => { s = s.replace(/\+/g, ' '); try { return decodeURIComponent(s); } catch (_) { return s; } };
class URLSearchParams {
	constructor(s) {
		hide(this, '_l', []); hide(this, '_of', null);
		if (s == null) return;
		if (typeof s === 'object' && typeof s[Symbol.iterator] === 'function') for (const [k, v] of s) this._l.push([String(k), String(v)]);
		else if (typeof s === 'object') for (const k of Object.keys(s)) this._l.push([k, String(s[k])]);
		else for (const p of String(s).replace(/^\?/, '').split('&')) if (p) { const i = p.indexOf('='); this._l.push(i < 0 ? [unpct(p), ''] : [unpct(p.slice(0, i)), unpct(p.slice(i + 1))]); }
	}
	_put() { if (this._of) { const s = this.toString(); this._of._p[6] = s && '?' + s; } }
	append(k, v) { this._l.push([String(k), String(v)]); this._put(); }
	delete(k, v) { this._l = this._l.filter(p => p[0] !== k || v !== undefined && p[1] !== v); this._put(); }
	get(k) { const p = this._l.find(p => p[0] === String(k)); return p ? p[1] : null; } getAll(k) { return this._l.filter(p => p[0] === k).map(p => p[1]); } has(k) { return this._l.some(p => p[0] === String(k)); }
	set(k, v) { const i = this._l.findIndex(p => p[0] === String(k)); if (i < 0) this._l.push([String(k), String(v)]); else { this._l = this._l.filter((p, j) => j <= i || p[0] !== String(k)); this._l[i] = [String(k), String(v)]; } this._put(); }
	sort() { this._l.sort((a, b) => a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0); this._put(); }
	forEach(f, self) { for (const [k, v] of this._l) f.call(self, v, k, this); }
	get size() { return this._l.length; }
	entries() { return this._l.map(p => p.slice()).values(); } keys() { return this._l.map(p => p[0]).values(); } values() { return this._l.map(p => p[1]).values(); } [Symbol.iterator]() { return this.entries(); }
	toString() { return this._l.map(([k, v]) => pct(k) + '=' + pct(v)).join('&'); }
}

const location = {
	assign: u => $.go(String(u)), replace: u => $.go(String(u)), reload: () => $.go($.here()), toString: () => $.here(),
	get href() { return $.here(); }, set href(u) { $.go(String(u)); }, get origin() { return originOf(parse($.here())); }, get host() { return new URL($.here()).host; }, ancestorOrigins: [],
};
PARTS.forEach((k, i) => { if (i !== 1 && i !== 2) Object.defineProperty(location, k, { get: () => parse($.here())[i], set(v) {
	const u = new URL($.here()), was = u.href;
	u[k] = v;
	if (k !== 'hash') $.go(u.href); else if (u.href !== was) toHash(u.href);
}, enumerable: true }); });

const states = [{ state: null, url: $.here() }];
let at = 0;
const history = {
	get length() { return states.length; }, get state() { return states[at].state; }, scrollRestoration: 'auto',
	pushState(s, _, u) { s = structuredClone(s); $.went(u == null ? $.here() : String(u), at + 1, true, false); states.length = ++at; states.push({ state: s, url: $.here() }); },
	replaceState(s, _, u) { s = structuredClone(s); $.went(u == null ? $.here() : String(u), at, false, false); states[at] = { state: s, url: $.here() }; },
	go(d) { if (d) setTimeout(() => travel(at + d), 0); else $.go($.here()); },
	back() { this.go(-1); }, forward() { this.go(1); },
};
const moved = was => {
	trusted(window, new events.PopStateEvent('popstate', { state: states[at].state }));
	const now = $.here();
	if (now !== was && now.split('#')[0] === was.split('#')[0]) trusted(window, new events.HashChangeEvent('hashchange', { oldURL: was, newURL: now }));
};
const travel = n => {
	if (n < 0 || n >= states.length || n === at) return;
	const was = $.here();
	$.went(states[at = n].url, n, false, false);
	moved(was);
};
const toHash = href => { // a place in this page, or what a script makes of it
	const was = $.here(), same = href === was;
	if (!same) { states.length = ++at; states.push({ state: null, url: href }); }
	$.went(href, at, !same, true);
	if (!same) setTimeout(() => moved(was), 0);
};

// --- the web ---

const bytes = b => b instanceof ArrayBuffer ? b : ArrayBuffer.isView(b) ? b.buffer.slice(b.byteOffset, b.byteOffset + b.byteLength) : $.encode(String(b));
const join = parts => { const l = parts.map(p => new Uint8Array(p instanceof Blob ? p._b : bytes(p))), out = new Uint8Array(l.reduce((n, p) => n + p.length, 0)); let i = 0; for (const p of l) { out.set(p, i); i += p.length; } return out.buffer; };
class Blob {
	constructor(parts, o) { hide(this, '_b', join(parts || [])); this.type = o && o.type || ''; }
	get size() { return this._b.byteLength; }
	stream() { const b = this._b; return new ReadableStream({ start: c => { if (b.byteLength) c.enqueue(new Uint8Array(b)); c.close(); } }); }
	arrayBuffer() { return Promise.resolve(this._b); } text() { return Promise.resolve($.decode(this._b, 'utf-8')); } slice(a, b, type) { return new Blob([this._b.slice(a, b)], { type }); }
}
class File extends Blob { constructor(p, name, o) { super(p, o); this.name = name; this.lastModified = 0; } }
class FileReader extends EventTarget {
	_done(r) { setTimeout(() => { this.result = r; this.readyState = 2; trusted(this, new Event('load')); trusted(this, new Event('loadend')); }, 0); }
	readAsText(b) { this._done($.decode(b._b, 'utf-8')); } readAsArrayBuffer(b) { this._done(b._b); } readAsDataURL(b) { this._done('data:' + b.type + ';base64,' + btoa(String.fromCharCode(...new Uint8Array(b._b)))); } abort() {}
}
ons(FileReader.prototype, ['load', 'loadend', 'error', 'abort', 'progress', 'loadstart']);
class Headers {
	constructor(h) { hide(this, '_m', new Map()); if (h) for (const [k, v] of h instanceof Headers || Array.isArray(h) || typeof h[Symbol.iterator] === 'function' ? h : Object.entries(h)) this.append(k, v); }
	append(k, v) { k = String(k).toLowerCase(); this._m.set(k, this._m.has(k) ? this._m.get(k) + ', ' + v : String(v)); }
	get(k) { const v = this._m.get(String(k).toLowerCase()); return v === undefined ? null : v; } has(k) { return this._m.has(String(k).toLowerCase()); } set(k, v) { this._m.set(String(k).toLowerCase(), String(v)); } delete(k) { this._m.delete(String(k).toLowerCase()); }
	forEach(f, self) { for (const [k, v] of this) f.call(self, v, k, this); } getSetCookie() { return []; }
	entries() { return Array.from(this._m).sort((a, b) => a[0] < b[0] ? -1 : 1).values(); } keys() { return Array.from(this.entries(), p => p[0]).values(); } values() { return Array.from(this.entries(), p => p[1]).values(); } [Symbol.iterator]() { return this.entries(); }
}
class ReadableStream { // one that has all it'll have
	constructor(src) { hide(this, '_q', []); hide(this, '_end', false); hide(this, '_pull', src && src.pull ? () => src.pull(this._c) : null); this.locked = false; hide(this, '_c', { enqueue: c => this._q.push(c), close: () => { this._end = true; }, error: e => { this._err = e; }, desiredSize: 1 }); if (src && src.start) src.start(this._c); }
	getReader() {
		this.locked = true;
		const read = async () => { if (!this._q.length && !this._end && this._pull) await this._pull(); if (this._err) throw this._err; return this._q.length ? { value: this._q.shift(), done: false } : { value: undefined, done: true }; };
		return { read, releaseLock: () => { this.locked = false; }, cancel: () => Promise.resolve(), closed: Promise.resolve() };
	}
	cancel() { return Promise.resolve(); }
	pipeThrough(t) { const r = this.getReader(); (async () => { const w = t.writable.getWriter(); for (;;) { const { value, done } = await r.read(); if (done) break; await w.write(value); } await w.close(); })(); return t.readable; }
	[Symbol.asyncIterator]() { const r = this.getReader(); return { next: r.read, return: () => Promise.resolve({ value: undefined, done: true }) }; }
}
const bodied = {
	_take() { if (this.bodyUsed) return Promise.reject(new TypeError('it was read already')); if (this._b != null) this.bodyUsed = true; return Promise.resolve(this._b == null ? new ArrayBuffer(0) : this._b); },
	arrayBuffer() { return this._take(); }, text() { return this._take().then(b => $.decode(b, 'utf-8')); }, json() { return this.text().then(JSON.parse); }, bytes() { return this._take().then(b => new Uint8Array(b)); },
	blob() { return this._take().then(b => new Blob([b], { type: this.headers.get('content-type') || '' })); }, formData() { return this.text().then(t => { const f = new FormData(); for (const [k, v] of new URLSearchParams(t)) f.append(k, v); return f; }); },
	get body() { if (this._b == null) return null; const b = this._b; return new ReadableStream({ start: c => { if (b.byteLength) c.enqueue(new Uint8Array(b)); c.close(); } }); },
};
const readBody = (o, b) => { // bytes, and what they are
	if (b == null) return null;
	let type = null;
	if (b instanceof URLSearchParams) { type = 'application/x-www-form-urlencoded;charset=UTF-8'; b = b.toString(); }
	else if (b instanceof FormData) {
		const mark = '----bro' + Math.random().toString(36).slice(2), parts = [];
		for (const [k, v] of b) { const blob = v instanceof Blob; parts.push(`--${mark}\r\nContent-Disposition: form-data; name="${k.replace(/"/g, '%22')}"${blob ? `; filename="${v.name || 'blob'}"\r\nContent-Type: ${v.type || 'application/octet-stream'}` : ''}\r\n\r\n`, v, '\r\n'); }
		parts.push(`--${mark}--\r\n`);
		type = 'multipart/form-data; boundary=' + mark; b = join(parts);
	} else if (b instanceof Blob) { type = b.type; b = b._b; } else if (typeof b === 'string') type = 'text/plain;charset=UTF-8';
	if (type && !o.headers.has('content-type')) o.headers.set('content-type', type);
	return bytes(b);
};
class Request {
	constructor(u, o) {
		o = o || {};
		const from = u instanceof Request ? u : null;
		this.url = from ? from.url : new URL(String(u), $.base()).href;
		this.method = String(o.method || from && from.method || 'GET').toUpperCase();
		this.headers = new Headers(o.headers || from && from.headers);
		for (const [k, d] of [['mode', 'cors'], ['credentials', 'same-origin'], ['redirect', 'follow'], ['cache', 'default'], ['signal', null], ['referrer', 'about:client'], ['integrity', '']]) this[k] = o[k] !== undefined ? o[k] : from ? from[k] : d;
		this.bodyUsed = false;
		hide(this, '_b', o.body != null ? readBody(this, o.body) : from ? from._b : null);
	}
	clone() { return new Request(this); }
}
class Response {
	constructor(b, o) { o = o || {}; this.status = o.status === undefined ? 200 : o.status; this.statusText = o.statusText || ''; this.headers = new Headers(o.headers); this.type = 'default'; this.url = ''; this.redirected = false; this.bodyUsed = false; hide(this, '_b', readBody(this, b)); }
	get ok() { return this.status >= 200 && this.status < 300; }
	clone() { const r = new Response(null, this); r._b = this._b; r.type = this.type; r.url = this.url; r.redirected = this.redirected; return r; }
	static json(v, o) { const r = new Response(JSON.stringify(v), o); r.headers.set('content-type', 'application/json'); return r; }
	static error() { const r = new Response(null, { status: 0 }); r.type = 'error'; return r; } static redirect(u, s) { return new Response(null, { status: s || 302, headers: { location: u } }); }
}
Object.defineProperties(Request.prototype, Object.getOwnPropertyDescriptors(bodied));
Object.defineProperties(Response.prototype, Object.getOwnPropertyDescriptors(bodied));
const aborted = s => s.reason === undefined ? new DOMException('it was aborted', 'AbortError') : s.reason;
const fetch = (u, o) => new Promise((ok, no) => {
	const q = new Request(u, o), s = q.signal;
	if (s && s.aborted) return no(aborted(s));
	const stop = $.fetch(q.method, q.url, Array.from(q.headers), q._b, q.mode, q.credentials, q.redirect, (err, status, statusText, headers, body, url, redirected, type) => {
		if (err !== null) return no(new TypeError('Failed to fetch: ' + err));
		const r = new Response(null, { status, statusText, headers });
		r._b = body; r.url = url; r.redirected = redirected; r.type = type;
		ok(r);
	});
	if (s) s.addEventListener('abort', () => { stop(); no(aborted(s)); });
});
class AbortSignal extends EventTarget {
	constructor() { super(); this.aborted = false; this.reason = undefined; }
	throwIfAborted() { if (this.aborted) throw aborted(this); }
	_go(r) { if (this.aborted) return; this.aborted = true; this.reason = r === undefined ? new DOMException('it was aborted', 'AbortError') : r; trusted(this, new Event('abort')); }
	static abort(r) { const s = new AbortSignal(); s._go(r); return s; } static timeout(ms) { const s = new AbortSignal(); setTimeout(() => s._go(new DOMException('it took too long', 'TimeoutError')), ms); return s; }
	static any(l) { const s = new AbortSignal(); for (const o of l) { if (o.aborted) s._go(o.reason); else o.addEventListener('abort', () => s._go(o.reason)); } return s; }
}
ons(AbortSignal.prototype, ['abort']);
class AbortController { constructor() { this.signal = new AbortSignal(); } abort(r) { this.signal._go(r); } }

class XMLHttpRequest extends EventTarget {
	constructor() { super(); Object.assign(this, { readyState: 0, status: 0, statusText: '', responseText: '', response: '', responseURL: '', responseType: '', responseXML: null, timeout: 0, withCredentials: false, upload: new EventTarget() }); hide(this, '_h', []); hide(this, '_r', null); hide(this, '_stop', null); }
	open(m, u) { this._m = m; this._u = String(u); this._h = []; this._state(1); }
	setRequestHeader(k, v) { this._h.push([String(k), String(v)]); }
	overrideMimeType() {} getResponseHeader(k) { return this._r ? this._r.get(k) : null; } getAllResponseHeaders() { return this._r ? Array.from(this._r, ([k, v]) => k + ': ' + v + '\r\n').join('') : ''; }
	_state(n) { this.readyState = n; trusted(this, new Event('readystatechange')); }
	_end(type) { this._stop = null; trusted(this, new events.ProgressEvent(type)); trusted(this, new events.ProgressEvent('loadend')); }
	send(b) {
		const h = new Headers(this._h), body = this._m.toUpperCase() === 'GET' ? null : readBody({ headers: h }, b);
		this._stop = $.fetch(this._m, this._u, Array.from(h), body, 'cors', this.withCredentials ? 'include' : 'same-origin', 'follow', (err, status, statusText, headers, buf, url) => {
			if (err !== null) { this._state(4); this._end('error'); return; }
			this._r = new Headers(headers); this.status = status; this.statusText = statusText; this.responseURL = url;
			this._state(2);
			const t = this.responseType;
			if (t === 'arraybuffer') this.response = buf; else if (t === 'blob') this.response = new Blob([buf], { type: this._r.get('content-type') || '' });
			else { const s = $.decode(buf, (/charset=([\w-]+)/i.exec(this._r.get('content-type') || '') || [])[1] || 'utf-8'); if (t === 'json') { try { this.response = JSON.parse(s); } catch (_) { this.response = null; } } else if (t === 'document') this.response = this.responseXML = $.parse(s); else { this.responseText = this.response = s; } }
			this._state(3); this._state(4); this._end('load');
		});
	}
	abort() { if (this._stop) { this._stop(); this._end('abort'); } this.readyState = 0; }
}
for (const [i, k] of ['UNSENT', 'OPENED', 'HEADERS_RECEIVED', 'LOADING', 'DONE'].entries()) XMLHttpRequest[k] = XMLHttpRequest.prototype[k] = i;
ons(XMLHttpRequest.prototype, ['load', 'loadend', 'loadstart', 'error', 'abort', 'timeout', 'progress', 'readystatechange']);

// What there's none of fails as it would with no network.
const dead = name => ({ [name]: class extends EventTarget { constructor(u) { super(); this.url = String(u); this.readyState = 3; setTimeout(() => { trusted(this, new Event('error')); trusted(this, new events.CloseEvent('close')); }, 0); } send() {} close() {} postMessage() {} terminate() {} } }[name]);
const WebSocket = dead('WebSocket'), EventSource = dead('EventSource'), Worker = dead('Worker'), SharedWorker = dead('SharedWorker');
for (const C of [WebSocket, EventSource, Worker]) { ons(C.prototype, ['open', 'message', 'error', 'close']); Object.assign(C, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 }); }
class MessagePort extends EventTarget { postMessage(d) { const to = this._to; setTimeout(() => trusted(to, new events.MessageEvent('message', { data: d })), 0); } start() {} close() {} }
ons(MessagePort.prototype, ['message']);
class MessageChannel { constructor() { this.port1 = new MessagePort(); this.port2 = new MessagePort(); hide(this.port1, '_to', this.port2); hide(this.port2, '_to', this.port1); } }
class BroadcastChannel extends EventTarget { constructor(n) { super(); this.name = n; } postMessage() {} close() {} }

// --- storage, text, and the rest ---

class Storage { constructor(m) { hide(this, '_m', m); }
	get length() { return Object.keys(this._m).length; } key(i) { const k = Object.keys(this._m)[i]; return k === undefined ? null : k; }
	getItem(k) { const v = this._m[k]; return v === undefined || typeof v === 'function' ? null : v; } setItem(k, v) { v = String(v); if (v.length > 5e6) throw new DOMException('too much', 'QuotaExceededError'); try { this._m[k] = v; } catch (_) { throw new DOMException('too much', 'QuotaExceededError'); } } removeItem(k) { delete this._m[k]; } clear() { for (const k of Object.keys(this._m)) delete this._m[k]; } }
const storage = m => new Proxy(new Storage(m), {
	get(t, k) { if (typeof k !== 'string' || k in t) { const v = Reflect.get(t, k, t); return typeof v === 'function' ? v.bind(t) : v; } const v = t.getItem(k); return v === null ? undefined : v; },
	set(t, k, v) { t.setItem(k, v); return true; }, deleteProperty(t, k) { t.removeItem(k); return true; }, has(t, k) { return k in t || t.getItem(k) !== null; },
	ownKeys(t) { return Object.keys(t._m); }, getOwnPropertyDescriptor(t, k) { const v = t.getItem(k); return v === null ? undefined : { value: v, writable: true, enumerable: true, configurable: true }; },
});
class TextEncoder { get encoding() { return 'utf-8'; } encode(s) { return new Uint8Array($.encode(s === undefined ? '' : String(s))); } encodeInto(s, u) { const b = this.encode(s); u.set(b.subarray(0, u.length)); return { read: s.length, written: Math.min(b.length, u.length) }; } }
class TextDecoder { constructor(l) { this.encoding = (l || 'utf-8').toLowerCase(); this.fatal = false; } decode(b) { return b === undefined ? '' : $.decode(bytes(b), this.encoding); } }
const structuredClone = v => {
	const seen = new Map();
	const copy = v => {
		if (typeof v === 'function' || typeof v === 'symbol') throw new DOMException("it can't be cloned", 'DataCloneError');
		if (typeof v !== 'object' || v === null) return v;
		if (seen.has(v)) return seen.get(v);
		let o;
		if (v instanceof Date) return new Date(+v);
		if (v instanceof RegExp) return new RegExp(v.source, v.flags);
		if (v instanceof ArrayBuffer) return v.slice(0);
		if (ArrayBuffer.isView(v)) return new v.constructor(v);
		if (v instanceof Map) { seen.set(v, o = new Map()); v.forEach((x, k) => o.set(copy(k), copy(x))); return o; }
		if (v instanceof Set) { seen.set(v, o = new Set()); v.forEach(x => o.add(copy(x))); return o; }
		if (v instanceof Error) { o = Object.create(Object.getPrototypeOf(v)); hide(o, 'message', v.message); hide(o, 'stack', v.stack); return o; }
		seen.set(v, o = Array.isArray(v) ? [] : {});
		for (const k of Object.keys(v)) o[k] = copy(v[k]);
		return o;
	};
	return copy(v);
};

const media = q => { // what's asked of a screen: ours is this wide, and nothing moves on it
	const one = q => {
		q = q.trim();
		if (/^not\s/.test(q)) return !one(q.slice(4));
		return q.replace(/^only\s+/, '').split(/\s+and\s+/).every(p => {
			p = p.trim().replace(/^\(|\)$/g, '').trim();
			if (p === 'screen' || p === 'all' || p === '') return true;
			let m = /^(min|max)-(width|height)\s*:\s*([\d.]+)(px|r?em)?$/.exec(p);
			const val = (n, u) => n * (u && u !== 'px' ? 16 : 1);
			if (m) { const x = m[2] === 'width' ? WIDE : HIGH, y = val(+m[3], m[4]); return m[1] === 'min' ? x >= y : x <= y; }
			m = /^(width|height)\s*([<>]=?)\s*([\d.]+)(px|r?em)?$/.exec(p);
			if (m) { const x = m[1] === 'width' ? WIDE : HIGH, y = val(+m[3], m[4]); return { '<': x < y, '<=': x <= y, '>': x > y, '>=': x >= y }[m[2]]; }
			if (/^orientation/.test(p)) return /landscape/.test(p) === WIDE > HIGH;
			return /^(prefers-reduced-motion\s*:\s*reduce|prefers-reduced-motion|prefers-color-scheme\s*:\s*light|monochrome|hover\s*:\s*none|any-hover\s*:\s*none|pointer\s*:\s*coarse|any-pointer\s*:\s*coarse|update\s*:\s*slow|scripting\s*:\s*enabled|display-mode\s*:\s*browser)$/.test(p);
		});
	};
	return String(q).toLowerCase().split(',').some(one);
};
class MediaQueryList extends EventTarget { constructor(q) { super(); this.media = q; this.matches = media(q); } addListener() {} removeListener() {} }
ons(MediaQueryList.prototype, ['change']);

const inline = /^(a|abbr|b|bdi|bdo|br|cite|code|data|dfn|em|i|img|kbd|label|mark|q|s|samp|small|span|strong|sub|sup|time|u|var|svg|font|tt|input|button|select|textarea)$/;
const displays = { li: 'list-item', table: 'table', tr: 'table-row', td: 'table-cell', th: 'table-cell', tbody: 'table-row-group', thead: 'table-header-group', script: 'none', style: 'none', head: 'none', title: 'none', template: 'none', meta: 'none', link: 'none' };
const computed = { visibility: 'visible', opacity: '1', position: 'static', overflow: 'visible', 'overflow-x': 'visible', 'overflow-y': 'visible', float: 'none', 'font-size': '16px', 'font-family': 'sans-serif', 'font-weight': '400', 'line-height': '24px', color: 'rgb(0, 0, 0)', 'background-color': 'rgba(0, 0, 0, 0)', 'background-image': 'none', transform: 'none', direction: 'ltr', 'box-sizing': 'border-box', 'z-index': 'auto', content: 'none', 'transition-duration': '0s', 'transition-delay': '0s', 'transition-property': 'all', 'animation-name': 'none', 'animation-duration': '0s', 'animation-delay': '0s', 'white-space': 'normal', cursor: 'auto', 'pointer-events': 'auto' };
const getComputedStyle = el => {
	const own = el.style;
	const get = k => {
		k = dash(k);
		const v = own.getPropertyValue(k);
		if (v) return v;
		if (k.startsWith('--')) { for (let p = el.parentElement; p; p = p.parentElement) { const v = p.style.getPropertyValue(k); if (v) return v; } return ''; }
		if (k === 'display') return el.hidden ? 'none' : displays[el.localName] || (inline.test(el.localName) ? 'inline' : 'block');
		if (k === 'width') return el.clientWidth + 'px';
		if (k === 'height') return el.clientHeight + 'px';
		if (/^(margin|padding|border-.*-width|top|left|right|bottom)/.test(k)) return '0px';
		return computed[k] || '';
	};
	return new Proxy({ getPropertyValue: get, getPropertyPriority: () => '', setProperty: noop, removeProperty: noop, length: 0, item: () => '' }, { get: (t, k) => typeof k !== 'string' || k in t ? t[k] : get(k), set: () => true, has: () => true });
};

const show = v => { // for the console
	if (typeof v === 'string') return v;
	if (v instanceof Error) return v.stack || String(v);
	if (v instanceof Element) return '<' + v.localName + '>';
	if (typeof v === 'object' && v !== null) try { return JSON.stringify(v) || String(v); } catch (_) {}
	try { return String(v); } catch (_) { return '?'; }
};
const console = {};
for (const k of ['log', 'info', 'warn', 'error', 'debug', 'trace', 'dir', 'table']) console[k] = (...a) => $.say(k, a.map(show).join(' '));
for (const k of ['group', 'groupCollapsed', 'groupEnd', 'time', 'timeEnd', 'timeLog', 'timeStamp', 'count', 'countReset', 'clear', 'profile', 'profileEnd', 'dirxml']) console[k] = noop;
console.assert = (ok, ...a) => { if (!ok) console.error('assertion failed', ...a); };

const setTimeout = (f, ms, ...a) => $.timer(typeof f === 'function' ? f : () => (0, eval)(String(f)), +ms || 0, false, ...a);
const setInterval = (f, ms, ...a) => $.timer(typeof f === 'function' ? f : () => (0, eval)(String(f)), +ms || 0, true, ...a);
const clearTimeout = id => { if (id != null) $.clear(+id || 0); };
const queueMicrotask = f => { Promise.resolve().then(() => { try { f(); } catch (e) { report(e); } }); };
// Frames are slow ones, ever slower: nothing on this screen needs them.
let frames = 0;
const requestAnimationFrame = f => $.timer(() => f($.now()), ++frames < 60 ? 16 : frames < 200 ? 100 : 500, false);
const requestIdleCallback = f => setTimeout(() => f({ didTimeout: false, timeRemaining: () => 50 }), 1);

class Performance extends EventTarget { now() { return $.now(); } mark(name) { return { name, entryType: 'mark', startTime: $.now(), duration: 0 }; } measure(name) { return { name, entryType: 'measure', startTime: 0, duration: $.now() }; } clearMarks() {} clearMeasures() {} getEntries() { return []; } getEntriesByType() { return []; } getEntriesByName() { return []; } setResourceTimingBufferSize() {} }
const performance = new Performance();
const began = Date.now();
performance.timeOrigin = began;
performance.timing = { navigationStart: began, fetchStart: began, responseStart: began, responseEnd: began, domLoading: began, domInteractive: began, domContentLoadedEventStart: began, domContentLoadedEventEnd: began, domComplete: began, loadEventStart: began, loadEventEnd: began };
performance.navigation = { type: 0, redirectCount: 0 };

const crypto = {
	getRandomValues(a) { new Uint8Array(a.buffer, a.byteOffset, a.byteLength).set(new Uint8Array($.random(a.byteLength))); return a; },
	randomUUID() { const b = new Uint8Array($.random(16)); b[6] = b[6] & 15 | 64; b[8] = b[8] & 63 | 128; const h = Array.from(b, x => x.toString(16).padStart(2, '0')).join(''); return [h.slice(0, 8), h.slice(8, 12), h.slice(12, 16), h.slice(16, 20), h.slice(20)].join('-'); },
};
const navigator = {
	userAgent: 'Mozilla/5.0 (X11; Linux armv7l) Gecko', appName: 'Netscape', appVersion: '5.0', appCodeName: 'Mozilla', product: 'Gecko', vendor: '', platform: 'Linux armv7l', language: 'en', languages: ['en'], onLine: true, cookieEnabled: true, doNotTrack: '1', globalPrivacyControl: true,
	hardwareConcurrency: 1, maxTouchPoints: 1, webdriver: false, plugins: [], mimeTypes: [], javaEnabled: () => false, sendBeacon: () => true, vibrate: () => false,
	clipboard: { writeText: () => Promise.reject(new DOMException('no clipboard', 'NotAllowedError')), readText: () => Promise.reject(new DOMException('no clipboard', 'NotAllowedError')) }, permissions: { query: () => Promise.resolve({ state: 'denied', addEventListener: noop }) },
	mediaDevices: undefined, connection: { saveData: true, effectiveType: '3g', addEventListener: noop },
};

// Intl, which the engine hasn't: enough to say a number or a date.
if (typeof window.Intl === 'undefined') {
	const two = n => String(n).padStart(2, '0'), MON = 'January February March April May June July August September October November December'.split(' '), DAY = 'Sunday Monday Tuesday Wednesday Thursday Friday Saturday'.split(' ');
	const opts = { resolvedOptions() { return { locale: 'en', timeZone: 'UTC', calendar: 'gregory', numberingSystem: 'latn', ...this._o }; } };
	class NumberFormat { constructor(_, o) { hide(this, '_o', o || {}); hide(this, 'format', n => this._f(n)); }
		_f(n) {
			const o = this._o; n = Number(n);
			if (!isFinite(n)) return String(n);
			if (o.style === 'percent') n *= 100;
			let unit = '';
			if (o.notation === 'compact') for (const [k, s] of [[1e9, 'B'], [1e6, 'M'], [1e3, 'K']]) if (Math.abs(n) >= k) { n /= k; unit = s; break; }
			const max = o.maximumFractionDigits !== undefined ? o.maximumFractionDigits : o.style === 'currency' ? 2 : o.style === 'percent' ? 0 : unit ? (Math.abs(n) < 10 ? 1 : 0) : Math.max(3, o.minimumFractionDigits || 0), min = o.minimumFractionDigits !== undefined ? o.minimumFractionDigits : o.style === 'currency' ? Math.min(2, max) : 0;
			let [i, f = ''] = Math.abs(n).toFixed(max).split('.');
			while (f.length > min && f.endsWith('0')) f = f.slice(0, -1);
			if (o.useGrouping !== false) i = i.replace(/\B(?=(\d{3})+$)/g, ',');
			return (n < 0 ? '-' : '') + (o.style === 'currency' ? ({ USD: '$', EUR: '€', GBP: '£', JPY: '¥' }[o.currency] || o.currency + ' ') : '') + i + (f && '.' + f) + unit + (o.style === 'percent' ? '%' : '') + (o.style === 'unit' && o.unit ? ' ' + o.unit : '');
		}
		formatToParts(n) { return [{ type: 'literal', value: this._f(n) }]; } }
	class DateTimeFormat { constructor(_, o) { hide(this, '_o', o || {}); hide(this, 'format', d => this._f(d)); }
		_f(d) {
			let o = this._o; d = d === undefined ? new Date() : new Date(d);
			if (isNaN(d)) throw new RangeError('Invalid time value');
			if (o.dateStyle || o.timeStyle) o = { ...(o.dateStyle === 'short' ? { year: 'numeric', month: 'numeric', day: 'numeric' } : o.dateStyle ? { year: 'numeric', month: o.dateStyle === 'medium' ? 'short' : 'long', day: 'numeric', weekday: o.dateStyle === 'full' ? 'long' : undefined } : {}), ...(o.timeStyle ? { hour: 'numeric', minute: '2-digit', second: o.timeStyle === 'short' ? undefined : '2-digit' } : {}) };
			if (!['weekday', 'year', 'month', 'day', 'hour', 'minute', 'second'].some(k => o[k])) o = { ...o, year: 'numeric', month: 'numeric', day: 'numeric' };
			const utc = o.timeZone === 'UTC' || o.timeZone === 'GMT', g = k => utc ? d['getUTC' + k]() : d['get' + k](), words = o.month === 'long' || o.month === 'short', day = o.day && (o.day === '2-digit' ? two(g('Date')) : g('Date')), year = o.year && (o.year === '2-digit' ? two(g('FullYear') % 100) : g('FullYear'));
			const month = o.month && (words ? MON[g('Month')].slice(0, o.month === 'short' ? 3 : 99) : o.month === '2-digit' ? two(g('Month') + 1) : g('Month') + 1), out = [];
			if (o.weekday) out.push(DAY[g('Day')].slice(0, o.weekday === 'long' ? 99 : 3));
			if (words) { const md = [month, day].filter(x => x).join(' '); out.push(md + (year ? (day ? ', ' : ' ') + year : '')); } else if (month || day || year) out.push([month, day, year].filter(x => x).join('/'));
			if (o.hour) { const h = g('Hours'), am = o.hour12 !== false && o.hourCycle !== 'h23'; out.push((am ? h % 12 || 12 : two(h)) + (o.minute ? ':' + two(g('Minutes')) : '') + (o.second ? ':' + two(g('Seconds')) : '') + (am ? h < 12 ? ' AM' : ' PM' : '')); }
			return out.join(', ');
		}
		formatToParts(d) { return [{ type: 'literal', value: this._f(d) }]; } formatRange(a, b) { return this._f(a) + ' – ' + this._f(b); } }
	class RelativeTimeFormat { constructor(_, o) { hide(this, '_o', o || {}); } format(n, u) { u = String(u).replace(/s$/, ''); if (this._o.numeric === 'auto' && u === 'day' && Math.abs(n) < 2) return ['yesterday', 'today', 'tomorrow'][n + 1]; const a = Math.abs(n), w = a + ' ' + u + (a === 1 ? '' : 's'); return n < 0 || Object.is(n, -0) ? w + ' ago' : 'in ' + w; } }
	class PluralRules { constructor(_, o) { hide(this, '_o', o || {}); } select(n) { if (this._o.type === 'ordinal') { const a = n % 10, b = n % 100; return a === 1 && b !== 11 ? 'one' : a === 2 && b !== 12 ? 'two' : a === 3 && b !== 13 ? 'few' : 'other'; } return n === 1 ? 'one' : 'other'; } }
	class Collator { constructor(_, o) { hide(this, '_o', o || {}); hide(this, 'compare', (a, b) => { if (this._o.numeric && a == +a && b == +b) return a - b; if (this._o.sensitivity === 'base' || this._o.sensitivity === 'accent') { a = a.toLowerCase(); b = b.toLowerCase(); } return a < b ? -1 : a > b ? 1 : 0; }); } }
	class ListFormat { constructor(_, o) { hide(this, '_o', o || {}); } format(l) { l = Array.from(l); const w = this._o.type === 'disjunction' ? 'or' : 'and'; return l.length < 2 ? l.join('') : l.length === 2 ? l.join(` ${w} `) : l.slice(0, -1).join(', ') + `, ${w} ` + l[l.length - 1]; } }
	class Segmenter { constructor(_, o) { hide(this, '_o', o || {}); } segment(s) { let i = 0; return (this._o.granularity === 'word' ? s.match(/\s+|\w+|[^\s\w]/g) || [] : Array.from(s)).map(x => { const r = { segment: x, index: i, isWordLike: /\w/.test(x) }; i += x.length; return r; }); } }
	class DisplayNames { constructor() {} of(c) { return c; } }
	class Locale { constructor(t) { this.baseName = String(t); this.language = this.baseName.split('-')[0]; } toString() { return this.baseName; } }
	const Intl = { NumberFormat, DateTimeFormat, RelativeTimeFormat, PluralRules, Collator, ListFormat, Segmenter, DisplayNames, Locale, getCanonicalLocales: l => [].concat(l || []), supportedValuesOf: () => [] };
	for (const C of Object.values(Intl)) if (C.prototype && C !== Locale) { Object.assign(C.prototype, opts); C.supportedLocalesOf = l => [].concat(l || []); }
	hide(window, 'Intl', Intl);
	const num = Number.prototype, date = Date.prototype;
	hide(num, 'toLocaleString', function (l, o) { return new NumberFormat(l, o)._f(this); });
	hide(date, 'toLocaleDateString', function (l, o) { return new DateTimeFormat(l, o)._f(this); });
	hide(date, 'toLocaleTimeString', function (l, o) { return new DateTimeFormat(l, o || { hour: 'numeric', minute: '2-digit', second: '2-digit' })._f(this); });
	hide(date, 'toLocaleString', function (l, o) { return new DateTimeFormat(l, o || { year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: '2-digit', second: '2-digit' })._f(this); });
}

function Image(w, h) { const i = doc.createElement('img'); if (w !== undefined) i.width = w; if (h !== undefined) i.height = h; return i; }
Image.prototype = P('img');
function Option(t, v, d, s) { const o = doc.createElement('option'); if (t !== undefined) o.text = t; if (v !== undefined) o.value = v; if (d || s) o.selected = true; return o; }
Option.prototype = P('option');
function Audio(u) { const a = doc.createElement('audio'); if (u) a.src = u; return a; }
Audio.prototype = P('audio');

// --- the window ---

class Window extends EventTarget { constructor() { super(); illegal(); } }
const put = (o, enumerable) => { for (const k of Object.keys(o)) Object.defineProperty(window, k, { value: o[k], writable: true, configurable: true, enumerable: !!enumerable }); };
put({ ...events, ...classes, EventTarget, CharacterData, Text, Comment, DocumentType, DocumentFragment, ShadowRoot, Document, HTMLDocument, Element, HTMLElement: HTMLElementC, SVGElement, SVGSVGElement, MathMLElement, DOMTokenList, CSSStyleDeclaration, CSSStyleSheet, Attr, DOMRect, DOMRectReadOnly: DOMRect,
	NodeFilter, TreeWalker, Range, XPathEvaluator, DOMParser, XMLSerializer, MutationObserver, IntersectionObserver, ResizeObserver, PerformanceObserver, URL, URLSearchParams, Blob, File, FileReader, FormData, Headers, Request, Response, ReadableStream, AbortController, AbortSignal, XMLHttpRequest, WebSocket, EventSource, Worker, MessageChannel, MessagePort, BroadcastChannel,
	Storage, TextEncoder, TextDecoder, MediaQueryList, Performance, Image, Option, Audio, Window });
put({
	window, self: window, top: window, parent: window, frames: window, document: doc, customElements, history, navigator, performance, crypto, console, localStorage: storage($.stored()), sessionStorage: storage({}),
	reportError: report, setTimeout, setInterval, clearTimeout, clearInterval: clearTimeout, queueMicrotask, requestAnimationFrame, cancelAnimationFrame: clearTimeout, requestIdleCallback, cancelIdleCallback: clearTimeout, structuredClone, fetch, getComputedStyle,
	atob: s => $.atob(String(s)), btoa: s => $.btoa(String(s)), matchMedia: q => new MediaQueryList(q), getSelection: () => selection,
	alert: s => $.alert(str(s)), confirm: s => { $.alert(str(s)); return true; }, prompt: () => null, print: noop, focus: noop, blur: noop, close: noop, stop: noop, postMessage(d) { setTimeout(() => trusted(window, new events.MessageEvent('message', { data: d, origin: location.origin, source: window })), 0); },
	open(u) { if (u) $.go(String(u)); return null; }, scroll: noop, scrollTo: noop, scrollBy: noop, moveTo: noop, resizeTo: noop,
	innerWidth: WIDE, innerHeight: HIGH, outerWidth: WIDE, outerHeight: HIGH, devicePixelRatio: 1, scrollX: 0, scrollY: 0, pageXOffset: 0, pageYOffset: 0, screenX: 0, screenY: 0, screenLeft: 0, screenTop: 0, name: '', closed: false, length: 0, opener: null, frameElement: null, origin: location.origin, isSecureContext: location.protocol === 'https:', status: '', crossOriginIsolated: false,
	screen: { width: WIDE, height: HIGH, availWidth: WIDE, availHeight: HIGH, colorDepth: 8, pixelDepth: 8, orientation: { type: WIDE > HIGH ? 'landscape-primary' : 'portrait-primary', angle: 0, addEventListener: noop } },
	visualViewport: { width: WIDE, height: HIGH, scale: 1, offsetTop: 0, offsetLeft: 0, addEventListener: noop, removeEventListener: noop }, CSS: { supports: () => true, escape: s => String(s).replace(/[^\w\u0080-￿-]/g, c => '\\' + c).replace(/^(-?)(\d)/, (_, d, n) => d + '\\3' + n + ' ') },
	addEventListener: EventTarget.prototype.addEventListener, removeEventListener: EventTarget.prototype.removeEventListener, dispatchEvent: EventTarget.prototype.dispatchEvent,
}, true);
Object.defineProperty(window, 'location', { get: () => location, set: u => $.go(String(u)), enumerable: true });
Object.defineProperty(window, 'event', { value: undefined, writable: true, configurable: true });
Object.defineProperty(window, '__ready', { value: 'loading', writable: true, enumerable: false });
for (const n of onNames.concat('unhandledrejection', 'rejectionhandled', 'storage', 'messageerror', 'languagechange')) if (n !== 'error') ons(window, [n]);
window.onerror = null;
try { Object.setPrototypeOf(window, Window.prototype); } catch (_) {}

// What's found by its name, if nothing else is called so: a form's fields
// (form.q), the document's forms and pictures (document.login). Proxies far
// up their prototypes, so only what's missing comes to them.
const byName = (proto, find) => Object.setPrototypeOf(proto, new Proxy(Object.create(Object.getPrototypeOf(proto)), {
	get: (t, k, o) => typeof k !== 'string' || k in t ? Reflect.get(t, k, o) : find(o, k),
}));
byName(classes.HTMLFormElement.prototype, (form, k) => {
	if (!form.elements || form === classes.HTMLFormElement.prototype) return;
	const l = form.elements.filter(e => e.name === k || e.id === k);
	return l.length > 1 ? l : l[0];
});
byName(Document.prototype, (d, k) => {
	if (d !== doc) return;
	for (const l of [doc.forms, doc.images]) for (const e of l) if (e.getAttribute('name') === k) return e;
});
})
