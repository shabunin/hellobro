// What small single-page sites do: an ES module, data fetched, views by
// history.pushState, a form, a component with a shadow, and a clock that
// would never stop.
import { h } from './app-lib.js';

class Badge extends HTMLElement {
	connectedCallback() {
		this.attachShadow({ mode: 'open' }).innerHTML = '<style>b { border: 2px solid; border-radius: 6px; padding: 2px 8px }</style><b><slot></slot></b>';
	}
}
customElements.define('my-badge', Badge);

const todo = [{ text: 'run scripts', done: true }, { text: 'tap a box', done: false }];
let n = 0;
const views = {
	'/app.html': async () => {
		const books = await (await fetch('/app.json')).json();
		return h('div', {}, h('h1', {}, 'Books'), h('p', {}, 'Got by fetch: ', h('my-badge', {}, books.length, ' books')),
			...books.map(b => h('div', { class: 'row' }, h('b', {}, b.title), ' — ' + b.by)));
	},
	'/todo': () => h('div', {}, h('h1', {}, 'To do'),
		...todo.map(t => h('div', { class: 'row' }, h('label', { class: t.done ? 'done' : '' },
			h('input', { type: 'checkbox', checked: t.done ? '' : null, onchange: e => { t.done = e.target.checked; show(); } }), ' ' + t.text))),
		h('form', { onsubmit: e => { e.preventDefault(); todo.push({ text: e.target.elements.what.value, done: false }); show(); } },
			h('p', {}, h('input', { name: 'what', placeholder: 'What to do' }), ' ', h('button', {}, 'Add')))),
	'/count': () => h('div', {}, h('h1', {}, 'Count: ' + n), h('p', {}, h('button', { onclick: () => { n++; show(); } }, 'One more'), ' ', h('button', { onclick: () => { n = 0; show(); } }, 'Again')),
		h('p', {}, 'The clock: ', h('span', { id: 'clock' }, '…'))),
};
const nav = h('nav', {}, ...[['/app.html', 'Books'], ['/todo', 'To do'], ['/count', 'Count']].map(([to, name]) =>
	h('a', { href: to, onclick: e => { e.preventDefault(); history.pushState(null, '', to); show(); } }, name)));
const view = h('main', { id: 'view' });
document.getElementById('app').append(nav, view);

async function show() {
	const at = location.pathname;
	for (const a of nav.children) a.classList.toggle('here', a.getAttribute('href') === at);
	view.replaceChildren(await views[at]());
	document.title = view.querySelector('h1').textContent;
}
addEventListener('popstate', show);
setInterval(() => { const c = document.getElementById('clock'); if (c) c.textContent = new Date(0).toISOString().slice(0, 10); }, 1000);
show();
