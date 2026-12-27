let bootMenuSaved = null;
let bootMenuPageEmulator = null;
let bootMenuModalEmulator = null;
let bootMenuRequest = 0;
let bootMenuTimer = null;

function bootMenuSettings() {
    return {
        title: document.getElementById('theme-title').value,
        menu_timeout: parseInt(document.getElementById('theme-timeout').value) || 0,
        default_menu_item: document.getElementById('theme-default-item').value,
        locked_menu_local_boot: document.getElementById('theme-locked-local-boot').checked,
        locked_menu_timeout: Number(document.getElementById('theme-locked-timeout').value),
    };
}

function bootMenuDraft() {
    if (!bootMenuSaved || isReadOnly()) return null;
    const settings = bootMenuSettings();
    return Object.keys(settings).some(key => settings[key] !== bootMenuSaved[key]) ? settings : null;
}

async function fetchBootMenu(mac) {
    const query = new URLSearchParams({ mac: (mac || '').trim() || 'unknown' });
    const draft = document.getElementById('boot-menu-tab').classList.contains('active') ? bootMenuDraft() : null;
    if (draft) query.set('draft', JSON.stringify(draft));
    const response = await authFetch(`${API_BASE}/clients/menu-preview?${query}`);
    const result = await response.json();
    if (!result.success) throw new Error(result.error || response.statusText);
    return { ...result.data, draft };
}

async function refreshBootMenuPage() {
    clearTimeout(bootMenuTimer);
    const request = ++bootMenuRequest;
    const draft = bootMenuDraft();
    const password = document.getElementById('theme-boot-password').value || document.getElementById('theme-remove-boot-password').checked;
    const notice = document.getElementById('boot-menu-draft');
    notice.dataset.i18n = password ? 'bootmenu.unsaved_password' : 'bootmenu.unsaved';
    notice.textContent = t(notice.dataset.i18n);
    notice.hidden = !draft && !password;
    try {
        const menu = await fetchBootMenu(document.getElementById('menu-preview-mac').value);
        if (request === bootMenuRequest) bootMenuPageEmulator.load(menu);
    } catch (error) {
        if (request !== bootMenuRequest) return;
        bootMenuPageEmulator.stop();
        showAlert(t('bootmenu.preview_failed') + ' ' + error.message, 'error');
    }
}

function scheduleBootMenuRefresh() {
    clearTimeout(bootMenuTimer);
    bootMenuTimer = setTimeout(refreshBootMenuPage, 400);
}

function bootMenuSettingsLoaded(theme) {
    const locked = theme.boot_password_required;
    document.getElementById('boot-menu-locked').classList.toggle('inactive', !locked);
    document.getElementById('boot-menu-locked-hint').hidden = locked;
    for (const field of document.querySelectorAll('#theme-form input, #theme-form select')) {
        if (isReadOnly()) field.disabled = true;
        else if (field.id !== 'theme-locked-timeout') field.disabled = false;
    }
    showBootMenuError('');
    bootMenuSaved = bootMenuSettings();
    bootMenuLayout.load();
    refreshBootMenuPage();
}

function showBootMenuError(message) {
    const error = document.getElementById('theme-error');
    const field = document.getElementById('theme-boot-password');
    const password = !!message && !!field.value;
    const described = field.getAttribute('aria-describedby').split(' ').filter(id => id !== error.id);
    error.textContent = message;
    error.hidden = !message;
    field.setAttribute('aria-describedby', (password ? [error.id, ...described] : described).join(' '));
    field.toggleAttribute('aria-invalid', password);
    if (password) {
        field.setAttribute('aria-invalid', 'true');
        field.closest('.form-group').append(error);
        field.focus();
    } else {
        document.querySelector('#theme-form .boot-menu-save').before(error);
    }
}

function showMenuPreviewView(view) {
    for (const name of ['emulator', 'script']) {
        const tab = document.getElementById(`menu-preview-${name}-tab`);
        tab.classList.toggle('active', name === view);
        tab.setAttribute('aria-selected', String(name === view));
        tab.tabIndex = name === view ? 0 : -1;
        document.getElementById(`menu-preview-${name}`).hidden = name !== view;
    }
}

function openMenuPreview(mac) {
    document.getElementById('menu-preview-draft').hidden = !menuPreviewData.draft;
    showMenuPreviewView('emulator');
    bootMenuModalEmulator.reload = () => previewBootMenu(mac);
    bootMenuModalEmulator.load(menuPreviewData);
    bootMenuModalEmulator.focus();
}

document.addEventListener('DOMContentLoaded', () => {
    bootMenuPageEmulator = new BootMenuEmulator(document.getElementById('boot-menu-emulator'), { reload: refreshBootMenuPage });
    bootMenuModalEmulator = new BootMenuEmulator(document.getElementById('menu-preview-emulator'));

    const form = document.getElementById('theme-form');
    form.addEventListener('input', scheduleBootMenuRefresh);
    const picker = document.getElementById('menu-preview-mac');
    picker.addEventListener('change', refreshBootMenuPage);
    picker.addEventListener('keydown', event => {
        if (event.key === 'Enter') refreshBootMenuPage();
    });

    for (const button of document.querySelectorAll('#boot-menu-tab [data-open-tab]')) {
        button.addEventListener('click', () => document.querySelector(`.sidebar-nav .nav-item[data-tab="${button.dataset.openTab}"]`).click());
    }

    const tabs = ['emulator', 'script'];
    for (const [index, name] of tabs.entries()) {
        const tab = document.getElementById(`menu-preview-${name}-tab`);
        tab.addEventListener('click', () => showMenuPreviewView(name));
        tab.addEventListener('keydown', event => {
            if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
            event.preventDefault();
            const next = tabs[1 - index];
            showMenuPreviewView(next);
            document.getElementById(`menu-preview-${next}-tab`).focus();
        });
    }

    const watch = (element, emulator) => new MutationObserver(() => {
        if (!element.classList.contains('active')) emulator.stop();
    }).observe(element, { attributes: true, attributeFilter: ['class'] });
    watch(document.getElementById('menu-preview-modal'), bootMenuModalEmulator);
    watch(document.getElementById('boot-menu-tab'), bootMenuPageEmulator);
});
