(() => {
  const search = document.getElementById('report-search');
  const query = document.getElementById('search-query');
  const previous = document.getElementById('search-previous');
  const next = document.getElementById('search-next');
  const status = document.getElementById('search-status');
  let index;
  let matches = [];
  let active = -1;

  function updateSearch() {
    matches[active]?.classList.remove('current-match');
    active = -1;
    const term = query.value.trim().toLowerCase();
    if (term && !index) {
      index = Array.from(document.querySelectorAll('[data-searchable]'), (entry) => ({
        entry, text: entry.textContent.toLowerCase(),
      }));
    }
    matches = term ? index.filter(({ text }) => text.includes(term)).map(({ entry }) => entry) : [];
    previous.disabled = next.disabled = matches.length === 0;
    status.textContent = !term ? '' : matches.length ? `${matches.length} found` : 'No matches';
  }

  function move(direction) {
    if (!matches.length) return;
    matches[active]?.classList.remove('current-match');
    active = active < 0 && direction < 0 ? matches.length - 1 : (active + direction + matches.length) % matches.length;
    const match = matches[active];
    const group = match.closest('.tool-group');
    if (group) group.open = true;
    const details = match.querySelector('details');
    if (details) details.open = true;
    match.classList.add('current-match');
    match.scrollIntoView({ block: 'start' });
    status.textContent = `${active + 1} of ${matches.length}`;
  }

  query.addEventListener('input', updateSearch);
  search.addEventListener('submit', (event) => {
    event.preventDefault();
    move(1);
  });
  previous.addEventListener('click', () => move(-1));
  document.getElementById('search-controls').hidden = false;
  updateSearch();

  function revealInstructions() {
    const instructions = document.querySelector('#instructions details');
    if (instructions && location.hash === '#instructions') instructions.open = true;
  }

  window.addEventListener('hashchange', revealInstructions);
  revealInstructions();

  const jump = document.getElementById('jump');
  if (jump) {
    jump.addEventListener('submit', (event) => {
      event.preventDefault();
      const number = document.getElementById('jump-number').valueAsNumber;
      const target = document.getElementById(`message-${number}`);
      if (!target) return;
      location.hash = target.id;
      target.focus({ preventScroll: true });
      target.scrollIntoView({ block: 'start' });
    });
    jump.hidden = false;
  }
})();
