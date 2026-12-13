(() => {
  const rows = document.querySelector('#outfit-rows');
  const add = document.querySelector('#add-piece');
  if (!rows || !add) return;

  add.addEventListener('click', () => {
    const row = rows.querySelector('[data-outfit-row]').cloneNode(true);
    row.querySelectorAll('select').forEach((select) => { select.selectedIndex = 0; });
    row.querySelector('[data-remove-row]').hidden = false;
    rows.appendChild(row);
    row.querySelector('select').focus();
  });

  rows.addEventListener('click', (event) => {
    const remove = event.target.closest('[data-remove-row]');
    if (remove) remove.closest('[data-outfit-row]').remove();
  });
})();
