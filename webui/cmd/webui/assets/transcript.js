import MarkdownIt from './markdown-it-15.0.3.mjs';

const parser = new MarkdownIt({ html: false });

export function initTranscript(root) {
	const toggle = root.querySelector('[data-transcript-view]');
	const buttons = toggle.querySelectorAll('button');
	let list = root.querySelector('#transcript-messages');
	let view = 'markdown';

	function prepareMessages(container) {
		return Array.from(container.querySelectorAll('[data-transcript-message]'), (entry) => {
			const raw = entry.querySelector('[data-raw]');
			const markdown = entry.querySelector('[data-markdown]');
			markdown.innerHTML = parser.render(raw.textContent);
			return { raw, markdown };
		});
	}

	let messages = prepareMessages(list);

	function updateView() {
		const showMarkdown = view === 'markdown';
		for (const { raw, markdown } of messages) {
			raw.hidden = showMarkdown;
			markdown.hidden = !showMarkdown;
		}
		for (const button of buttons) {
			button.setAttribute('aria-pressed', String(button.value === view));
		}
		toggle.hidden = messages.length === 0;
	}

	for (const button of buttons) {
		button.addEventListener('click', () => {
			view = button.value;
			updateView();
		});
	}
	updateView();

	const refresh = root.querySelector('.transcript-refresh');
	const refreshButton = refresh.querySelector('button');
	const status = refresh.querySelector('[role="status"]');

	refresh.addEventListener('submit', async (event) => {
		event.preventDefault();
		if (refreshButton.hasAttribute('aria-disabled')) return;

		refreshButton.setAttribute('aria-disabled', 'true');
		status.textContent = 'Refreshing…';
		try {
			const url = new URL(window.location.href);
			url.searchParams.set('fragment', 'transcript');
			const response = await fetch(url);
			if (!response.ok) throw new Error('Transcript request failed');

			const fragment = document.createElement('template');
			fragment.innerHTML = await response.text();
			const nextList = fragment.content.querySelector('#transcript-messages');
			if (!nextList) throw new Error('Transcript fragment missing');

			messages = prepareMessages(nextList);
			list.replaceWith(nextList);
			list = nextList;
			updateView();
			status.textContent = 'Transcript refreshed.';
		} catch {
			status.textContent = 'Could not refresh the transcript. Try again.';
		} finally {
			refreshButton.removeAttribute('aria-disabled');
		}
	});
}

const standalone = document.querySelector('[data-transcript]');
if (standalone) initTranscript(standalone);
