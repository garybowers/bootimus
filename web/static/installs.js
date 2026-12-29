let installOptions = null;
let installTarget = null;
let setupCopyFrom = null;
let setupSavedAccounts = [];

function installEl(id) {
    return document.getElementById(id);
}

async function installAPI(path, body) {
    const options = body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
    const response = await authFetch(`${API_BASE}${path}`, options);
    return response.json();
}

async function loadInstallOptions() {
    const result = await installAPI('/installs/options');
    if (!result.success) throw new Error(result.error || t('install.request_failed'));
    installOptions = result.data;
    return installOptions;
}

function installLines(id) {
    return installEl(id).value.split('\n').map(line => line.trim()).filter(Boolean);
}

function fillChoices(id, choices, selected) {
    installEl(id).innerHTML = choices.map(choice => `<option value="${escapeHtml(choice.value)}"${choice.value === selected ? ' selected' : ''}>${escapeHtml(choice.label)}</option>`).join('');
}

function setupImage() {
    return installOptions?.images.find(image => image.filename === installEl(setupInFile() ? 'answer-image' : 'dp-image-select').value);
}

function setupMethod() {
    if (setupInFile()) return 'form';
    return document.querySelector('#deployment-profile-form [name="install_method"]:checked').value;
}

function updateSetupForm() {
    const method = setupMethod();
    if (!setupInFile()) installEl('dp-autoinstall-group').hidden = method !== 'file';
    installEl('dp-setup').hidden = method !== 'form';
    installEl('dp-setup').disabled = method !== 'form';
    const image = setupImage();
    const system = installEl('dp-setup-system');
    if (image?.system) system.value = image.system;
    system.disabled = Boolean(image?.system);
    document.querySelectorAll('#dp-setup [data-setup-system]').forEach(element => { element.hidden = element.dataset.setupSystem !== system.value; });
    const disk = installEl('dp-setup-disk-choice').value === 'named';
    installEl('dp-setup-disk-group').hidden = !disk;
    installEl('dp-setup-disk').required = disk && method === 'form';
    installEl('dp-setup-disk').placeholder = system.value === 'windows' ? '0' : '/dev/sda';
    installEl('dp-setup-editions').innerHTML = (image?.editions || []).map(edition => `<option value="${escapeHtml(edition.name)}"></option>`).join('');
}

function accountHTML(account, n) {
    const id = `dp-account-${n}`;
    const field = (name, label, value, extra = '') => `
        <div class="form-group">
            <label for="${id}-${name}">${escapeHtml(t(label))}</label>
            <input type="text" id="${id}-${name}" data-account="${name}" value="${escapeHtml(value || '')}" autocomplete="off" spellcheck="false" ${extra}>
        </div>`;
    return `
        <div class="setup-account" role="group" aria-labelledby="${id}-title">
            <div class="setup-account-heading">
                <strong id="${id}-title">${escapeHtml(t('setup.account', { n }))}</strong>
                <button type="button" class="btn btn-sm" data-remove-account aria-label="${escapeHtml(t('setup.account_remove', { n }))}">${escapeHtml(t('drivers.remove'))}</button>
            </div>
            <div class="setup-grid">
                ${field('username', 'setup.username', account.username, 'required')}
                ${field('full_name', 'setup.full_name', account.full_name)}
            </div>
            <div class="form-group checkbox-group">
                <input type="checkbox" id="${id}-admin" data-account="admin" ${account.admin ? 'checked' : ''}>
                <label for="${id}-admin">${escapeHtml(t('setup.admin'))}</label>
            </div>
            <div class="form-group">
                <label for="${id}-password">${escapeHtml(t('setup.password'))}</label>
                <input type="password" id="${id}-password" data-account="password" autocomplete="new-password" ${account.has_password ? `aria-describedby="${id}-saved"` : ''}>
                ${account.has_password ? `
                <small id="${id}-saved" class="setup-help">${escapeHtml(t('setup.password_saved'))}</small>
                <div class="checkbox-group">
                    <input type="checkbox" id="${id}-forget" data-account="forget">
                    <label for="${id}-forget">${escapeHtml(t('setup.password_remove'))}</label>
                </div>` : ''}
            </div>
            <div class="form-group" data-setup-system="linux">
                <label for="${id}-keys">${escapeHtml(t('setup.keys'))}</label>
                <textarea id="${id}-keys" data-account="ssh_keys" rows="2" spellcheck="false" aria-describedby="${id}-keys-help">${escapeHtml((account.ssh_keys || []).join('\n'))}</textarea>
                <small id="${id}-keys-help" class="setup-help">${escapeHtml(t('setup.keys_help'))}</small>
            </div>
        </div>`;
}

function renderSetupAccounts(accounts) {
    setupSavedAccounts = accounts.map(account => Boolean(account.has_password));
    installEl('dp-setup-accounts').innerHTML = accounts.map((account, i) => accountHTML(account, i + 1)).join('');
    updateSetupForm();
}

function readSetupAccounts() {
    return [...document.querySelectorAll('#dp-setup-accounts .setup-account')].map((row, i) => {
        const field = name => row.querySelector(`[data-account="${name}"]`);
        const saved = setupSavedAccounts[i] && !field('forget')?.checked;
        const windows = installEl('dp-setup-system').value === 'windows';
        return {
            username: field('username').value.trim(), full_name: field('full_name').value.trim(), admin: field('admin').checked,
            password: field('password').value, has_password: Boolean(saved),
            ssh_keys: windows ? [] : field('ssh_keys').value.split('\n').map(key => key.trim()).filter(Boolean),
        };
    });
}

function changeSetupAccounts(change) {
    const accounts = readSetupAccounts();
    const passwords = accounts.map(account => account.password);
    change(accounts, passwords);
    renderSetupAccounts(accounts);
    document.querySelectorAll('#dp-setup-accounts [data-account="password"]').forEach((input, i) => { input.value = passwords[i] || ''; });
}

function defaultSetup() {
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
    const wanted = navigator.language.replace('-', '_');
    const language = installOptions.languages.find(choice => choice.value === wanted) || installOptions.languages.find(choice => choice.value.startsWith(wanted.slice(0, 2)));
    const keyboard = installOptions.keyboards.find(choice => choice.value === wanted.slice(-2).toLowerCase()) || installOptions.keyboards.find(choice => choice.value === 'us');
    return { system: 'linux', disk_choice: 'only', layout: 'plain', language: language?.value || 'en_GB', keyboard: keyboard?.value, timezone: zone, accounts: [{ admin: true }] };
}

async function fillSetupForm(profile, copy) {
    await loadInstallOptions();
    setupCopyFrom = profile ? profile.id : null;
    const setup = profile?.setup || defaultSetup();
    if (!setupInFile()) {
        const method = profile?.setup ? 'form' : profile?.auto_install_file ? 'file' : 'none';
        document.querySelector(`#deployment-profile-form [name="install_method"][value="${method}"]`).checked = true;
    }
    installEl('dp-setup-future').hidden = !profile || Boolean(copy);
    installEl('dp-setup-system').value = setup.system;
    fillChoices('dp-setup-language', installOptions.languages, setup.language);
    fillChoices('dp-setup-keyboard', installOptions.keyboards, setup.keyboard);
    installEl('dp-setup-timezones').innerHTML = (Intl.supportedValuesOf?.('timeZone') || []).map(zone => `<option value="${zone}"></option>`).join('');
    installEl('dp-setup-timezone').value = setup.timezone;
    const mirror = setup.mirror ? `${setup.mirror}/${setup.mirror_channel}` : '';
    const mirrors = installOptions.mirrors.flatMap(item => item.channels.map(channel => ({ value: `${item.name}/${channel}`, label: `${item.name} / ${channel} (${item.format})` })));
    if (mirror && !mirrors.some(choice => choice.value === mirror)) mirrors.push({ value: mirror, label: mirror });
    fillChoices('dp-setup-mirror', [{ value: '', label: t('setup.mirror_none') }, ...mirrors], mirror);
    installEl('dp-setup-disk-choice').value = setup.disk_choice || 'only';
    installEl('dp-setup-disk').value = setup.disk || '';
    installEl('dp-setup-layout').value = setup.layout || 'plain';
    installEl('dp-setup-packages').value = (setup.packages || []).join('\n');
    installEl('dp-setup-commands').value = setup.commands || '';
    installEl('dp-setup-edition').value = setup.edition || '';
    installEl('dp-setup-key').value = '';
    installEl('dp-setup-key-saved').hidden = !setup.has_product_key;
    installEl('dp-setup-key-forget').checked = false;
    installEl('dp-setup-preview').hidden = true;
    renderSetupAccounts(setup.accounts || []);
}

function readSetupForm() {
    const windows = installEl('dp-setup-system').value === 'windows';
    const [mirror = '', channel = ''] = windows ? [] : installEl('dp-setup-mirror').value.split('/');
    return {
        system: installEl('dp-setup-system').value, accounts: readSetupAccounts(),
        disk_choice: installEl('dp-setup-disk-choice').value, disk: installEl('dp-setup-disk').value.trim(),
        layout: windows ? 'plain' : installEl('dp-setup-layout').value,
        language: installEl('dp-setup-language').value, keyboard: installEl('dp-setup-keyboard').value, timezone: installEl('dp-setup-timezone').value.trim(),
        packages: windows ? [] : installLines('dp-setup-packages'), mirror, mirror_channel: channel,
        commands: installEl('dp-setup-commands').value, edition: windows ? installEl('dp-setup-edition').value.trim() : '',
        product_key: windows ? installEl('dp-setup-key').value.trim() : '',
        has_product_key: windows && !installEl('dp-setup-key-saved').hidden && !installEl('dp-setup-key-forget').checked,
    };
}

async function previewSetup() {
    const box = installEl('dp-setup-preview');
    const image = installEl('dp-image-select').value;
    box.hidden = false;
    if (!image) {
        box.textContent = t('setup.preview_image');
        return;
    }
    try {
        const result = await installAPI(`/deployment-profiles/preview${setupCopyFrom ? `?copy_from=${setupCopyFrom}` : ''}`, { setup: readSetupForm(), image_filename: image });
        box.textContent = result.success ? result.data.content : result.error;
    } catch (_) {
        box.textContent = t('install.request_failed');
    }
}

async function showInstallDialog({ macs = [], group = null }) {
    try {
        await Promise.all([loadInstallOptions(), loadDeploymentProfiles(true)]);
    } catch (error) {
        showAlert(error.message, 'error');
        return;
    }
    installTarget = { macs, group };
    const form = installEl('install-form');
    form.reset();
    installEl('install-result').innerHTML = '';
    const names = macs.map(mac => clients.find(client => client.mac_address === mac)?.name || mac);
    installEl('install-machines').innerHTML = (group ? [t('install.group', { name: group.name })] : names).map(name => `<li>${escapeHtml(name)}</li>`).join('');
    fillChoices('install-profile', [{ value: '', label: t('install.profile_own') }, ...deploymentProfiles.map(profile => ({ value: String(profile.id), label: profile.name }))], '');
    fillChoices('install-image', [{ value: '', label: t('install.image_profile') }, ...installOptions.images.map(image => ({ value: image.filename, label: image.name }))], '');
    installEl('install-single').hidden = macs.length !== 1;
    showModal('install-modal');
}

function installNames(results) {
    return `<ul>${results.map(result => `<li><strong>${escapeHtml(result.name || result.mac)}</strong>: ${escapeHtml(result.error || result.start_error)}</li>`).join('')}</ul>`;
}

async function submitInstall(event) {
    event.preventDefault();
    const form = event.target;
    const button = form.querySelector('[type="submit"]');
    const single = installTarget.macs.length === 1;
    const box = installEl('install-result');
    button.disabled = true;
    box.innerHTML = '';
    let result;
    try {
        result = await installAPI('/installs/order', {
            clients: installTarget.macs, groups: installTarget.group ? [installTarget.group.id] : [],
            profile_id: Number(installEl('install-profile').value) || 0, image_filename: installEl('install-image').value,
            hostname: single ? installEl('install-hostname').value.trim() : '', disk: single ? installEl('install-disk').value.trim() : '',
            start: form.elements.start.value,
        });
    } catch (_) {
        result = { success: false, error: t('install.request_failed') };
    }
    button.disabled = false;
    const results = result.data || [];
    const refused = results.filter(item => item.error);
    const unstarted = results.filter(item => item.start_error);
    if (!result.success && !refused.length) {
        box.innerHTML = `<div class="alert alert-error" role="alert">${escapeHtml(result.error)}</div>`;
        return;
    }
    const ready = results.length - refused.length;
    if (ready) {
        showAlert(t('install.ready', { count: ready }) + (results.some(item => item.started === 'woken') ? ` ${t('install.woken')}` : ''), 'success');
        loadClients();
        if (clientDetailMac) loadClientInstallHistory(clientDetailMac, 'client-detail-installs');
    }
    if (!refused.length && !unstarted.length) {
        closeModal('install-modal');
        return;
    }
    installTarget = { macs: refused.map(item => item.mac), group: null };
    installEl('install-single').hidden = installTarget.macs.length !== 1;
    button.disabled = !refused.length;
    box.innerHTML = [
        refused.length ? `<div class="alert alert-error" role="alert">${escapeHtml(t('install.failed'))}${installNames(refused)}</div>` : '',
        unstarted.length ? `<div class="alert alert-info" role="alert">${escapeHtml(t('install.start_failed'))}${installNames(unstarted)}</div>` : '',
    ].join('');
}

async function cancelInstall(id, mac, containerId) {
    try {
        const response = await authFetch(`${API_BASE}/installs/cancel?id=${id}`, { method: 'POST' });
        const result = await response.json();
        showAlert(result.success ? t('install.cancelled') : result.error, result.success ? 'success' : 'error');
    } catch (_) {
        showAlert(t('install.request_failed'), 'error');
    }
    loadClientInstallHistory(mac, containerId);
    loadClients();
}

document.addEventListener('DOMContentLoaded', () => {
    installEl('install-form').addEventListener('submit', submitInstall);
    installEl('deployment-profile-form').addEventListener('change', event => {
        if (event.target.matches('[name="install_method"], #dp-image-select, #dp-setup-system, #dp-setup-disk-choice')) updateSetupForm();
    });
    installEl('dp-setup-add-account').addEventListener('click', () => {
        changeSetupAccounts((accounts, passwords) => { accounts.push({ admin: accounts.length === 0 }); passwords.push(''); });
        document.querySelector('#dp-setup-accounts .setup-account:last-child [data-account="username"]').focus();
    });
    installEl('dp-setup-accounts').addEventListener('click', event => {
        const button = event.target.closest('[data-remove-account]');
        if (!button) return;
        const row = button.closest('.setup-account');
        const position = [...row.parentElement.children].indexOf(row);
        changeSetupAccounts((accounts, passwords) => { accounts.splice(position, 1); passwords.splice(position, 1); });
        installEl('dp-setup-add-account').focus();
    });
    installEl('dp-setup-preview-button').addEventListener('click', previewSetup);
});
