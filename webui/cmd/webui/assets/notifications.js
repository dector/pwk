const toggle = document.querySelector('#desktop-notifications');
const status = document.querySelector('#desktop-notification-status');
const preference = 'pwk.desktop-notifications';
let socket;
let retry;
let retryDelay = 1000;

function stop() {
	clearTimeout(retry);
	const previous = socket;
	socket = undefined;
	previous?.close();
}

function remember(enabled) {
	try {
		localStorage.setItem(preference, enabled ? 'on' : 'off');
	} catch {
		// The toggle still works for this page when storage is disabled.
	}
}

function connect() {
	if (!toggle.checked || Notification.permission !== 'granted' || socket) return;
	const url = new URL('/app/notifications', location.href);
	url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
	const current = new WebSocket(url);
	socket = current;
	status.textContent = 'Connecting…';

	current.addEventListener('message', ({ data }) => {
		if (socket !== current) return;
		const event = JSON.parse(data);
		if (event.ready === true) {
			retryDelay = 1000;
			status.textContent = 'On while this page is open';
			return;
		}
		const label = event.type === 'reply_ready' ? 'Reply ready'
			: event.type === 'run_failed' ? 'Run failed' : '';
		if (!label || typeof event.huddle_uid !== 'string' || !/^[a-z0-9]+$/.test(event.huddle_uid)) return;
		let notification;
		try {
			notification = new Notification(`PWK: ${label}`, {
				body: event.title || 'Untitled session',
				tag: `pwk-${event.id}`,
			});
		} catch {
			stop();
			toggle.checked = false;
			remember(false);
			status.textContent = 'This browser could not show desktop notifications';
			return;
		}
		notification.onclick = () => {
			window.focus();
			notification.close();
			window.location.assign(`/h/${event.huddle_uid}`);
		};
	});

	current.addEventListener('close', () => {
		if (socket !== current) return;
		socket = undefined;
		status.textContent = 'Disconnected. Reconnecting…';
		retry = setTimeout(connect, retryDelay);
		retryDelay = Math.min(retryDelay * 2, 30000);
	});
}

function permissionDenied() {
	toggle.checked = false;
	status.textContent = 'Blocked in browser settings';
}

if (!window.isSecureContext || !('Notification' in window)) {
	status.textContent = 'Desktop notifications are unavailable on this page';
} else {
	toggle.disabled = false;
	try {
		toggle.checked = localStorage.getItem(preference) === 'on';
	} catch {
		// Default to off.
	}
	if (Notification.permission === 'denied') permissionDenied();
	else if (Notification.permission !== 'granted') toggle.checked = false;
	connect();

	toggle.addEventListener('change', async () => {
		if (!toggle.checked) {
			stop();
			remember(false);
			status.textContent = 'Off';
			return;
		}
		toggle.disabled = true;
		try {
			const permission = Notification.permission === 'default'
				? await Notification.requestPermission() : Notification.permission;
			if (permission === 'granted') {
				remember(true);
				retryDelay = 1000;
				connect();
			} else if (permission === 'denied') {
				permissionDenied();
			} else {
				toggle.checked = false;
				status.textContent = 'Permission not granted';
			}
		} catch {
			toggle.checked = false;
			status.textContent = 'Could not enable desktop notifications';
		} finally {
			toggle.disabled = false;
		}
	});

	window.addEventListener('pagehide', stop);
	window.addEventListener('pageshow', (event) => {
		if (event.persisted) connect();
	});
}
