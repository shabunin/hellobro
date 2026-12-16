export function h(tag, attrs, ...kids) {
	const el = document.createElement(tag);
	for (const [k, v] of Object.entries(attrs)) {
		if (typeof v === 'function') el.addEventListener(k.slice(2), v);
		else if (v !== null) el.setAttribute(k, v);
	}
	el.append(...kids.map(k => k instanceof Node ? k : String(k)));
	return el;
}
