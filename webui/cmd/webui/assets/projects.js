for (const project of document.querySelectorAll('details[data-project-key]')) {
	const key = `pwk:expanded:${project.dataset.projectKey}`;
	try {
		project.open = localStorage.getItem(key) === 'true';
	} catch {
		// The browser may block storage. The group still works normally.
	}

	let open = project.open;
	project.addEventListener('toggle', () => {
		if (project.open === open) return;
		open = project.open;
		try {
			if (open) {
				localStorage.setItem(key, 'true');
			} else {
				localStorage.removeItem(key);
			}
		} catch {
			// Keep the current page usable if storage is unavailable or full.
		}
	});
}
