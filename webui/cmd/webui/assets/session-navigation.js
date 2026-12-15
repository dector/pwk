const sessions = document.querySelector('#sessions');
const panel = document.querySelector('#transcript-panel');
const sessionsTitle = document.title;
let sessionsScroll = 0;
let opener;
let pending;

function isPlainClick(event) {
	return !event.defaultPrevented && event.button === 0 &&
		!event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;
}

async function showTranscript() {
	pending?.abort();
	const request = new AbortController();
	pending = request;
	sessions.hidden = true;
	panel.hidden = false;
	document.title = 'Transcript · PWK Web UI';
	const loading = document.createElement('p');
	loading.setAttribute('role', 'status');
	loading.textContent = 'Loading transcript…';
	panel.replaceChildren(loading);
	window.scrollTo(0, 0);

	try {
		const url = new URL(window.location.href);
		url.searchParams.set('fragment', 'view');
		const [response, { initTranscript }] = await Promise.all([
			fetch(url, { signal: request.signal }),
			import('./transcript.js'),
		]);
		const fragment = document.createElement('template');
		fragment.innerHTML = await response.text();
		if (request.signal.aborted) return;
		const transcript = fragment.content.querySelector('[data-transcript]');
		if (!transcript) throw new Error('Transcript view missing');
		panel.replaceChildren(transcript);
		initTranscript(transcript);
		transcript.querySelector('h1').focus({ preventScroll: true });
	} catch {
		if (!request.signal.aborted) window.location.reload();
	} finally {
		if (pending === request) pending = undefined;
	}
}

sessions.addEventListener('click', (event) => {
	const link = event.target.closest('.preview-open[href]');
	if (!link || !isPlainClick(event)) return;

	event.preventDefault();
	opener = link;
	sessionsScroll = window.scrollY;
	history.scrollRestoration = 'manual';
	history.pushState({ pwkTranscript: true }, '', link.href);
	showTranscript();
});

panel.addEventListener('click', (event) => {
	if (!isPlainClick(event) || !event.target.closest('[data-all-sessions]')) return;
	event.preventDefault();
	history.back();
});

window.addEventListener('popstate', () => {
	if (history.state?.pwkTranscript) {
		showTranscript();
		return;
	}
	if (sessions.hidden) {
		pending?.abort();
		panel.hidden = true;
		panel.replaceChildren();
		sessions.hidden = false;
		document.title = sessionsTitle;
		window.scrollTo(0, sessionsScroll);
		opener?.focus({ preventScroll: true });
	}
});
