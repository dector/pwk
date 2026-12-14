import MarkdownIt from './markdown-it-15.0.3.mjs';

const toggle = document.querySelector('[data-transcript-view]');
const messages = Array.from(document.querySelectorAll('[data-transcript-message]'), (entry) => ({
	raw: entry.querySelector('[data-raw]'),
	markdown: entry.querySelector('[data-markdown]'),
}));

if (toggle && messages.length) {
	const parser = new MarkdownIt({ html: false });
	const buttons = toggle.querySelectorAll('button');

	for (const { raw, markdown } of messages) {
		markdown.innerHTML = parser.render(raw.textContent);
	}

	function setView(view) {
		const showMarkdown = view === 'markdown';
		for (const { raw, markdown } of messages) {
			raw.hidden = showMarkdown;
			markdown.hidden = !showMarkdown;
		}
		for (const button of buttons) {
			button.setAttribute('aria-pressed', String(button.value === view));
		}
	}

	for (const button of buttons) {
		button.addEventListener('click', () => setView(button.value));
	}
	setView('markdown');
	toggle.hidden = false;
}
