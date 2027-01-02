const FOCUSABLE_SELECTOR = [
    'a[href]', 'button:not([disabled])', 'input:not([disabled]):not([type="hidden"])',
    'select:not([disabled])', 'textarea:not([disabled])', 'summary', '[tabindex]',
].map(selector => `${selector}:not([tabindex="-1"])`).join(', ');

const dialogStack = [];
let lastFocus = null;
let focusFallbackTimer = null;
let generatedIdCount = 0;

function isShown(el) {
    return !!el && el.isConnected && el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden';
}

function ensureId(el, prefix) {
    if (!el.id) el.id = `${prefix}-${++generatedIdCount}`;
    return el.id;
}

function announce(message, assertive) {
    const region = document.getElementById(assertive ? 'live-assertive' : 'live-polite');
    if (!region || !message) return;
    const line = document.createElement('div');
    line.textContent = message;
    setTimeout(() => region.appendChild(line), 50);
    setTimeout(() => line.remove(), 10000);
}

function focusableIn(root) {
    return [...root.querySelectorAll(FOCUSABLE_SELECTOR)].filter(isShown);
}

function focusElement(el, options) {
    if (!el) return false;
    if (!el.matches(FOCUSABLE_SELECTOR) && !el.hasAttribute('tabindex')) el.tabIndex = -1;
    el.focus(options);
    return document.activeElement === el;
}

function spokenText(el) {
    const copy = el.cloneNode(true);
    copy.querySelectorAll('[aria-hidden="true"]').forEach(hidden => hidden.remove());
    return copy.textContent.trim();
}

function focusSignature(el) {
    return [
        el.tagName, el.getAttribute('onclick'), el.getAttribute('onchange'), el.getAttribute('name'),
        el.getAttribute('type'), el.getAttribute('aria-label'), el.dataset.focusKey,
        el.matches('button, a, summary') ? spokenText(el).slice(0, 80) : '',
    ].join('|');
}

function describeFocus(el) {
    const container = el.parentElement && el.parentElement.closest('[id]');
    const signature = focusSignature(el);
    const peers = container ? [...container.querySelectorAll(el.tagName)] : [el];
    return {
        el, signature, id: el.id, tag: el.tagName,
        containerIds: ancestorIds(el),
        index: peers.filter(peer => focusSignature(peer) === signature).indexOf(el),
        position: peers.indexOf(el),
        total: peers.length,
        disabled: false,
        managed: !!el.closest('.xterm, .emulator'),
    };
}

function ancestorIds(el) {
    const ids = [];
    for (let node = el.parentElement; node && node !== document.body; node = node.parentElement) {
        if (node.id) ids.push(node.id);
    }
    return ids;
}

function findFocus(described) {
    if (!described) return null;
    if (isShown(described.el)) return described.el;
    if (described.id) {
        const same = document.getElementById(described.id);
        if (isShown(same)) return same;
    }
    const container = document.getElementById(described.containerIds[0]);
    if (!container) return null;
    const peers = [...container.querySelectorAll(described.tag)];
    const matches = peers.filter(peer => focusSignature(peer) === described.signature);
    const match = matches[described.index] || matches[0] || (peers.length === described.total ? peers[described.position] : null);
    return isShown(match) ? match : null;
}

function fallbackFocus(described) {
    const top = topDialog();
    if (top) return focusElement(top.content);
    for (const id of described ? described.containerIds : []) {
        const container = document.getElementById(id);
        if (!isShown(container) || container.id === 'main-app') continue;
        const target = container.querySelector('.table-scroll') || container.querySelector('h2, h3');
        if (isShown(target)) return focusElement(target);
    }
    return focusPageHeading();
}

function focusIsLost() {
    const active = document.activeElement;
    if (!active || active === document.body) return true;
    return !!lastFocus && active === lastFocus.el && (active.disabled || !isShown(active));
}

function recoverFocus() {
    if (!lastFocus || !focusIsLost() || lastFocus.managed) return;
    const described = lastFocus;
    if (described.el.isConnected && described.el.disabled) {
        described.disabled = true;
        return;
    }
    if (described.el.isConnected && !isShown(described.el)) {
        const replacement = described.el.parentElement && focusableIn(described.el.parentElement)[0];
        if (replacement) focusElement(replacement);
        else fallbackFocus(described);
        return;
    }
    if (described.el.isConnected && !described.disabled) return;
    const target = findFocus(described);
    clearTimeout(focusFallbackTimer);
    if (target && !target.disabled) {
        focusElement(target, { preventScroll: !!target.closest('[data-keeps-scroll]') });
        return;
    }
    focusFallbackTimer = setTimeout(() => {
        if (lastFocus === described && focusIsLost()) fallbackFocus(described);
    }, 1500);
}

function headingFor(el) {
    let scope = el;
    while ((scope = scope.parentElement && scope.parentElement.closest('details, [role="tabpanel"], .modal-content, .card, .tab-content'))) {
        const headings = [...scope.querySelectorAll('h2, h3, h4, summary')].filter(heading =>
            heading.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING
            && (heading.closest('section')?.contains(el) ?? true));
        if (headings.length) return headings[headings.length - 1].textContent.trim().replace(/\s+/g, ' ');
    }
    return '';
}

const scrollRegionObserver = new ResizeObserver(entries => entries.forEach(({ target }) => {
    const region = target.closest('.table-scroll');
    if (region) updateScrollRegion(region);
}));

function updateScrollRegion(region) {
    const scrolls = region.scrollWidth > region.clientWidth || region.scrollHeight > region.clientHeight;
    if (!scrolls) {
        if (document.activeElement !== region) ['tabindex', 'role', 'aria-label'].forEach(name => region.removeAttribute(name));
        return;
    }
    region.tabIndex = 0;
    region.setAttribute('role', 'region');
    region.setAttribute('aria-label', headingFor(region) || t('ui.table'));
}

function rowNameCell(row) {
    return row.querySelector('[data-row-name]')
        || [...row.cells].find(cell => !cell.matches('.col-check, .col-logo') && cell.textContent.trim());
}

function enhanceTable(table) {
    const name = headingFor(table);
    if (name && !table.hasAttribute('aria-label')) table.setAttribute('aria-label', name);
    table.querySelectorAll('thead th:not([scope])').forEach(th => { th.scope = 'col'; });
    table.querySelectorAll('tbody tr:not(.tr-group)').forEach(row => {
        const buttons = row.querySelectorAll('td .btn:not([aria-describedby])');
        const cell = buttons.length ? rowNameCell(row) : null;
        if (!cell) return;
        const id = ensureId(cell, 'row-name');
        buttons.forEach(button => { if (!cell.contains(button)) button.setAttribute('aria-describedby', id); });
    });
    const region = table.closest('.table-scroll');
    if (region) {
        scrollRegionObserver.observe(region);
        scrollRegionObserver.observe(table);
        updateScrollRegion(region);
    }
}

function handleMutations(records) {
    const tables = new Set();
    let removed = false;
    let changed = false;
    for (const record of records) {
        if (record.type === 'attributes') { changed = true; continue; }
        if (record.removedNodes.length) removed = true;
        for (const node of record.addedNodes) {
            if (node.nodeType !== Node.ELEMENT_NODE) continue;
            if (node.matches('table')) tables.add(node);
            node.querySelectorAll('table').forEach(table => tables.add(table));
        }
    }
    tables.forEach(enhanceTable);
    if (removed) recoverFocus();
    else if (changed && lastFocus) requestAnimationFrame(recoverFocus);
}

function renderKeepingScroll(container, html) {
    const before = container.querySelector('.table-scroll');
    const left = before ? before.scrollLeft : 0;
    const top = before ? before.scrollTop : 0;
    container.setAttribute('data-keeps-scroll', '');
    container.innerHTML = html;
    const after = container.querySelector('.table-scroll');
    if (after) {
        after.scrollLeft = left;
        after.scrollTop = top;
    }
}

function topDialog() {
    return dialogStack[dialogStack.length - 1] || null;
}

function prepareDialog(modal) {
    const content = modal.querySelector('.modal-content');
    if (!content || content.hasAttribute('role')) return content;
    content.setAttribute('role', 'dialog');
    content.setAttribute('aria-modal', 'true');
    content.tabIndex = -1;
    const heading = content.querySelector('h2');
    if (heading) content.setAttribute('aria-labelledby', ensureId(heading, `${modal.id}-title`));
    const intro = content.querySelector(':scope > p');
    if (intro) content.setAttribute('aria-describedby', ensureId(intro, `${modal.id}-intro`));
    const form = content.querySelector('form');
    if (form && form.querySelector('[required]') && /\*\s*<\/label>/.test(form.innerHTML)) {
        const hint = document.createElement('p');
        hint.className = 'required-hint';
        hint.dataset.i18n = 'form.required_hint';
        hint.textContent = t('form.required_hint');
        form.prepend(hint);
    }
    return content;
}

function refreshInert() {
    document.querySelectorAll('[data-inert-behind-dialog]').forEach(el => {
        el.inert = false;
        el.removeAttribute('data-inert-behind-dialog');
    });
    const login = document.getElementById('login-screen');
    const top = topDialog();
    const front = isShown(login) ? login : top && top.modal;
    for (let node = front; node && node !== document.body; node = node.parentElement) {
        for (const sibling of node.parentElement.children) {
            if (sibling === node || sibling.inert || sibling.matches('script, [aria-live], .notification-container')) continue;
            sibling.inert = true;
            sibling.setAttribute('data-inert-behind-dialog', '');
        }
    }
}

function initialDialogFocus(content) {
    const marked = content.querySelector('[data-initial-focus]');
    if (isShown(marked) && !marked.disabled) return marked;
    return focusableIn(content).find(el =>
        el.matches('input:not([readonly]):not([type="file"]), select, textarea') && !el.closest('details')) || content;
}

function dialogOpened(modal) {
    const content = prepareDialog(modal);
    if (!content) return;
    const existing = dialogStack.find(entry => entry.modal === modal);
    if (existing) return;
    const active = document.activeElement;
    const opener = active && active !== document.body ? describeFocus(active) : lastFocus;
    dialogStack.push({ modal, content, opener, dirty: false });
    modal.style.zIndex = 1000 + dialogStack.length;
    refreshInert();
    if (!isShown(document.getElementById('login-screen'))) focusElement(initialDialogFocus(content));
}

function dialogClosed(modal) {
    const index = dialogStack.findIndex(entry => entry.modal === modal);
    if (index < 0) return;
    const [entry] = dialogStack.splice(index, 1);
    modal.style.zIndex = '';
    refreshInert();
    if (index < dialogStack.length || isShown(document.getElementById('login-screen'))) return;
    const target = findFocus(entry.opener);
    if (!target || !focusElement(target)) fallbackFocus(entry.opener);
}

function requestDialogClose(entry) {
    if (entry.dirty && !confirm(t('dialog.discard_confirm'))) return;
    closeModal(entry.modal.id);
}

function markDialogDirty(event) {
    if (!event.target.closest || event.target.closest('[type="search"], [data-no-guard], .xterm, .emulator')) return;
    const entry = dialogStack.find(({ modal }) => modal.contains(event.target));
    if (entry) entry.dirty = event.type !== 'reset';
}

function trapDialogTab(event, entry) {
    const inside = focusableIn(entry.content);
    const notices = focusableIn(document.getElementById('notification-container') || entry.content.ownerDocument.createElement('div'));
    const order = [...inside, ...notices];
    if (!order.length) {
        event.preventDefault();
        focusElement(entry.content);
        return;
    }
    const active = document.activeElement;
    const first = order[0];
    const last = order[order.length - 1];
    let target = null;
    if (event.shiftKey && (active === first || active === entry.content)) target = last;
    else if (event.shiftKey && active === notices[0] && inside.length) target = inside[inside.length - 1];
    else if (!event.shiftKey && active === last) target = first;
    else if (!event.shiftKey && notices.length && active === inside[inside.length - 1]) target = notices[0];
    if (!target) return;
    event.preventDefault();
    focusElement(target);
}

function handleDialogKeys(event) {
    if (event.defaultPrevented || event.isComposing || isShown(document.getElementById('login-screen'))) return;
    const entry = topDialog();
    if (event.key === 'Tab' && entry) {
        trapDialogTab(event, entry);
        return;
    }
    if (event.key !== 'Escape' || event.target.closest('.xterm')) return;
    if (event.target.matches('input[type="search"]') && event.target.value) return;
    if (entry) requestDialogClose(entry);
    else if (closeUserProfile(true)) event.preventDefault();
    else if (closeNav(true)) event.preventDefault();
}

function wireDialogBackdrop(modal) {
    if (!modal.id || modal.dataset.backdropWired) return;
    modal.dataset.backdropWired = '1';
    let pressedOnBackdrop = false;
    modal.addEventListener('pointerdown', event => { pressedOnBackdrop = event.target === modal; });
    modal.addEventListener('click', event => {
        const entry = topDialog();
        if (event.target === modal && pressedOnBackdrop && entry && entry.modal === modal) requestDialogClose(entry);
    });
}

function setupSubtabs(root) {
    root.querySelectorAll('.subtabs:not([role="tablist"])').forEach(list => {
        list.setAttribute('role', 'tablist');
        list.querySelectorAll('.subtab').forEach(tab => {
            tab.setAttribute('role', 'tab');
            const panel = document.getElementById(tab.dataset.panel
                || (tab.dataset.subtab && `${tab.dataset.subtab}-subtab`)
                || (tab.dataset.propsTab && `props-${tab.dataset.propsTab}-content`));
            if (panel) {
                tab.setAttribute('aria-controls', panel.id);
                panel.setAttribute('role', 'tabpanel');
                ensureId(tab, 'subtab');
            }
        });
        selectSubtab(list, tab => tab.classList.contains('active'));
        list.addEventListener('keydown', moveBetweenSubtabs);
    });
}

function selectSubtab(list, isSelected) {
    list.querySelectorAll('.subtab').forEach(tab => {
        const selected = !!isSelected(tab);
        tab.classList.toggle('active', selected);
        tab.setAttribute('aria-selected', String(selected));
        tab.tabIndex = selected ? 0 : -1;
        const panel = selected && document.getElementById(tab.getAttribute('aria-controls'));
        if (panel) panel.setAttribute('aria-labelledby', tab.id);
    });
}

function moveBetweenSubtabs(event) {
    const tabs = [...event.currentTarget.querySelectorAll('.subtab')].filter(isShown);
    const current = tabs.indexOf(event.target);
    if (current < 0) return;
    const next = {
        ArrowRight: (current + 1) % tabs.length,
        ArrowLeft: (current - 1 + tabs.length) % tabs.length,
        Home: 0,
        End: tabs.length - 1,
    }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    tabs[next].click();
    tabs[next].focus();
}

function activePagePanel() {
    return document.querySelector('.tab-content.active');
}

function focusPageHeading() {
    const panel = activePagePanel();
    const heading = panel && [...panel.querySelectorAll('h2')].find(isShown);
    return focusElement(heading || document.getElementById('main-content'));
}

function updatePageTitle() {
    const app = t('app.title');
    const item = document.querySelector('.sidebar-nav .nav-item.active');
    if (isShown(document.getElementById('login-screen'))) document.title = `${t('login.signin')} – ${app}`;
    else document.title = item ? `${item.textContent.trim()} – ${app}` : app;
}

function setCurrentPage(tab) {
    document.querySelectorAll('.sidebar-nav .nav-item').forEach(item => {
        const current = item.dataset.tab === tab;
        item.classList.toggle('active', current);
        if (current) item.setAttribute('aria-current', 'page');
        else item.removeAttribute('aria-current');
    });
    updatePageTitle();
}

function skipToContent(event) {
    event.preventDefault();
    focusElement(document.getElementById('main-content'));
}

function toggleNav() {
    const open = !document.body.classList.contains('nav-open');
    document.body.classList.toggle('nav-open', open);
    document.getElementById('nav-toggle').setAttribute('aria-expanded', String(open));
    if (open) focusElement(document.querySelector('.sidebar-nav .nav-item.active') || document.querySelector('.sidebar-nav .nav-item'));
}

function closeNav(returnFocus) {
    if (!document.body.classList.contains('nav-open')) return false;
    document.body.classList.remove('nav-open');
    const toggle = document.getElementById('nav-toggle');
    toggle.setAttribute('aria-expanded', 'false');
    if (returnFocus && isShown(toggle)) toggle.focus();
    return true;
}

function setUserProfileOpen(open) {
    document.getElementById('user-profile-dropdown').classList.toggle('show', open);
    document.querySelector('.user-profile-button').setAttribute('aria-expanded', String(open));
}

function closeUserProfile(returnFocus) {
    if (!document.getElementById('user-profile-dropdown').classList.contains('show')) return false;
    setUserProfileOpen(false);
    if (returnFocus) document.querySelector('.user-profile-button').focus();
    return true;
}

function autoUpdatesPaused() {
    return localStorage.getItem('bootimus_pause_updates') === '1';
}

function toggleAutoUpdates() {
    const paused = !autoUpdatesPaused();
    localStorage.setItem('bootimus_pause_updates', paused ? '1' : '0');
    syncAutoUpdatesButton();
    announce(t(paused ? 'ui.updates_paused' : 'ui.updates_resumed'));
}

function syncAutoUpdatesButton() {
    document.getElementById('pause-updates-btn').setAttribute('aria-pressed', String(autoUpdatesPaused()));
}

function statusDot(on, label) {
    const text = escapeHtml(label);
    return `<span class="status-dot ${on ? 'on' : 'off'}" role="img" aria-label="${text}" title="${text}"></span>`;
}

function progressBarHTML(percent, label, className, id) {
    const value = Math.max(0, Math.min(100, Math.round(Number(percent) || 0)));
    return `<div class="${className || 'progress-bar'}" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${value}" aria-label="${escapeHtml(label)}"><div class="${className === 'get-iso-bar' ? 'get-iso-bar-fill' : 'progress-fill'}"${id ? ` id="${escapeHtml(id)}"` : ''} style="width: ${value}%"></div></div>`;
}

function setProgress(fill, percent) {
    if (!fill) return;
    fill.style.width = percent + '%';
    const bar = fill.closest('[role="progressbar"]');
    if (bar) bar.setAttribute('aria-valuenow', String(Math.round(Number(percent) || 0)));
}

function clearFieldError(input) {
    const note = document.getElementById(input.dataset.errorId || '');
    if (note) note.remove();
    const described = (input.getAttribute('aria-describedby') || '').split(' ').filter(id => id && id !== input.dataset.errorId);
    if (described.length) input.setAttribute('aria-describedby', described.join(' '));
    else input.removeAttribute('aria-describedby');
    input.removeAttribute('aria-invalid');
    delete input.dataset.errorId;
}

function showFieldError(input, message) {
    if (!input) return;
    clearFieldError(input);
    const note = document.createElement('small');
    note.className = 'field-error';
    note.textContent = message;
    input.dataset.errorId = ensureId(note, 'field-error');
    input.insertAdjacentElement('afterend', note);
    input.setAttribute('aria-describedby', `${input.getAttribute('aria-describedby') || ''} ${note.id}`.trim());
    input.setAttribute('aria-invalid', 'true');
    input.addEventListener('input', () => clearFieldError(input), { once: true });
    input.addEventListener('change', () => clearFieldError(input), { once: true });
    focusElement(input);
}

function announceFilterResults(input) {
    const scope = input.closest('.modal-content, .card') || document.body;
    const rows = [...scope.querySelectorAll('tbody tr:not(.tr-group), .api-row, .get-iso-row, .node-pick')].filter(isShown);
    announce(t('ui.filter_results', { n: rows.length }));
}

function setupAccessibility() {
    document.querySelectorAll('.modal').forEach(modal => {
        prepareDialog(modal);
        wireDialogBackdrop(modal);
    });
    setupSubtabs(document);
    syncAutoUpdatesButton();
    document.querySelectorAll('table').forEach(enhanceTable);
    new MutationObserver(handleMutations).observe(document.body, {
        childList: true, subtree: true, attributes: true, attributeFilter: ['disabled', 'hidden', 'style'],
    });

    document.addEventListener('focusin', event => {
        clearTimeout(focusFallbackTimer);
        lastFocus = event.target === document.body ? null : describeFocus(event.target);
    });
    document.addEventListener('pointerdown', event => {
        const row = event.target.closest('tr.row-clickable');
        const opener = event.target.closest(FOCUSABLE_SELECTOR) || (row && row.querySelector('.row-open'));
        lastFocus = null;
        if (opener) setTimeout(() => { if (focusIsLost() && opener.isConnected) lastFocus = describeFocus(opener); });
    }, true);
    document.addEventListener('keydown', handleDialogKeys);
    document.addEventListener('change', markDialogDirty);
    document.addEventListener('reset', markDialogDirty, true);

    let filterTimer = null;
    document.addEventListener('input', event => {
        markDialogDirty(event);
        if (!event.target.matches('input[type="search"]')) return;
        clearTimeout(filterTimer);
        filterTimer = setTimeout(() => announceFilterResults(event.target), 700);
    });
}

document.addEventListener('DOMContentLoaded', setupAccessibility);
