const MIRROR_PIN_SHOWN = 30;
const MIRROR_DOWNGRADE = { pacman: 'pacman -Syuu', rpm: 'dnf distro-sync' };

let mirrorPinForm = null;
let mirrorPinSearch = 0;
let mirrorPinTimer = null;
let mirrorApprovals = new Map();

function mirrorCanApprove() {
    return mirrorDetail.format !== 'apt' && !isReadOnly();
}

async function mirrorForced(work) {
    try {
        return await work(undefined);
    } catch (error) {
        if (!error.data?.problems) throw error;
        if (!confirm(`${error.message}.\n\n${t('mirrors.pins.anyway_confirm')}`)) return null;
        return work(true);
    }
}

function renderMirrorPins() {
    const pins = mirrorDetail.pins || [];
    const command = MIRROR_DOWNGRADE[mirrorDetail.format];
    mirrorEl('mirror-pins-help').textContent = t(command ? 'mirrors.pins.help' : 'mirrors.pins.help_apt');
    mirrorEl('mirror-pins-add').disabled = !mirrorDetail.snapshots.length;
    const container = mirrorEl('mirror-pins');
    if (!pins.length) {
        container.innerHTML = `<p class="mirror-empty">${mirrorText('mirrors.pins.none')}</p>`;
        return;
    }
    const rows = pins.map(pin => {
        const held = pin.kind === 'hold';
        return `<tr>
            <td><strong>${escapeHtml(pin.name)}</strong></td>
            <td>${escapeHtml(pin.version)} <span class="badge ${held ? 'badge-warning' : 'badge-success'}">${mirrorText(held ? 'mirrors.pins.kind_hold' : 'mirrors.pins.kind_approve')}</span></td>
            <td>${escapeHtml(pin.channel)}</td>
            <td>${pin.newest ? escapeHtml(pin.newest) : `<span class="mirror-sub">${mirrorText('mirrors.pins.gone')}</span>`}</td>
            <td class="mirror-pin-details">${pin.note ? `<div>${escapeHtml(pin.note)}</div>` : ''}<div class="mirror-sub">${escapeHtml([pin.created_by, mirrorDate(pin.created_at)].filter(Boolean).join(', '))}</div></td>
            <td class="mirror-actions">${mirrorButton('unpin', held ? 'mirrors.pins.release' : 'mirrors.pins.withdraw', { channel: pin.channel, package: pin.name }, 'admin-only')}</td>
        </tr>`;
    });
    container.innerHTML = mirrorTable(['mirrors.compare.package', 'mirrors.pins.version', 'mirrors.channel', 'mirrors.pins.newest', 'mirrors.pins.details', 'mirrors.actions'], rows)
        + (command ? `<p class="mirror-sub">${mirrorText('mirrors.pins.advice', { command })}</p>` : '');
}

function openMirrorPinForm(kind, { packages = [], channels }) {
    mirrorPinForm = { kind, packages: packages.map(p => ({ ...p })), versions: {} };
    const hold = kind === 'hold';
    const form = mirrorEl('mirror-pin-form');
    form.reset();
    mirrorEl('mirror-pin-title').textContent = hold ? t('mirrors.pins.hold_title', { name: mirrorDetail.name }) : t('mirrors.pins.approve_title', { channel: channels[0] });
    mirrorEl('mirror-pin-search-group').hidden = !hold;
    mirrorEl('mirror-pin-found').innerHTML = '';
    mirrorEl('mirror-pin-channels-group').hidden = !hold;
    mirrorEl('mirror-pin-channels').innerHTML = mirrorDetail.channels.map((channel, i) => `
        <div class="checkbox-group"><input type="checkbox" id="mirror-pin-channel-${i}" name="channel" value="${escapeHtml(channel.name)}" ${!channels || channels.includes(channel.name) ? 'checked' : ''}><label for="mirror-pin-channel-${i}">${escapeHtml(channel.name)}</label></div>`).join('');
    mirrorEl('mirror-pin-submit').textContent = t(hold ? 'mirrors.pins.hold' : 'mirrors.pins.approve');
    showMirrorPinResult('');
    renderMirrorPinPackages();
    openModal('mirror-pin-modal');
    form.elements[hold ? 'search' : 'note'].focus();
}

function showMirrorPinResult(html, actions = false) {
    mirrorEl('mirror-pin-result').innerHTML = html;
    mirrorEl('mirror-pin-complete').hidden = !actions;
    mirrorEl('mirror-pin-force').hidden = !actions;
}

function mirrorVersionOptions(pkg) {
    const known = mirrorPinForm.versions[pkg.name];
    const options = known ? known.versions.map(v => ({ version: v.version, where: v.archive ? t('mirrors.pins.from_archive') : `#${v.snapshot}` })) : [];
    if (pkg.version && !options.some(o => o.version === pkg.version)) options.unshift({ version: pkg.version });
    return options.map(option => {
        const channels = Object.entries(known?.channels || {}).filter(([, version]) => version === option.version).map(([name]) => name);
        const detail = [option.where, channels.length ? t('mirrors.pins.now_in', { channels: channels.join(', ') }) : ''].filter(Boolean).join(', ');
        return `<option value="${escapeHtml(option.version)}" ${option.version === pkg.version ? 'selected' : ''}>${escapeHtml(option.version + (detail ? ` (${detail})` : ''))}</option>`;
    }).join('') || `<option value="">${mirrorText('mirrors.pins.loading')}</option>`;
}

function renderMirrorPinPackages() {
    const { kind, packages, versions } = mirrorPinForm;
    mirrorEl('mirror-pin-packages').innerHTML = packages.map((pkg, i) => `
        <li>
            <strong>${escapeHtml(pkg.name)}</strong>
            ${kind === 'hold'
                ? `<select data-pin-version="${i}" aria-label="${mirrorText('mirrors.pins.version_of', { package: pkg.name })}">${mirrorVersionOptions(pkg)}</select>`
                : `<span>${escapeHtml(pkg.version || '')}</span>`}
            <button type="button" class="btn btn-sm" data-pin-remove="${i}" aria-label="${mirrorText('mirrors.pins.remove_package', { package: pkg.name })}">${mirrorText('mirrors.remove')}</button>
            ${versions[pkg.name]?.archive_error ? `<p class="mirror-sub mirror-message">${mirrorText('mirrors.pins.archive_failed', { error: versions[pkg.name].archive_error })}</p>` : ''}
        </li>`).join('');
    mirrorEl('mirror-pin-chosen').hidden = !packages.length;
    mirrorEl('mirror-pin-submit').disabled = !packages.length;
}

async function loadMirrorVersions(pkg) {
    const form = mirrorPinForm;
    try {
        const versions = (await mirrorAPI('/versions', { query: { name: mirrorDetail.name, package: pkg.name } })).data;
        if (form !== mirrorPinForm) return;
        form.versions[pkg.name] = versions;
        pkg.version ||= versions.channels.stable || Object.values(versions.channels)[0] || versions.versions[0].version;
        renderMirrorPinPackages();
    } catch (error) {
        if (form === mirrorPinForm) showMirrorPinResult(`<div class="alert alert-error mirror-message">${escapeHtml(error.message)}</div>`);
    }
}

function searchMirrorPackages(value) {
    clearTimeout(mirrorPinTimer);
    const search = ++mirrorPinSearch;
    const found = mirrorEl('mirror-pin-found');
    const query = value.trim();
    if (!query) {
        found.innerHTML = '';
        return;
    }
    mirrorPinTimer = setTimeout(async () => {
        try {
            const packages = (await mirrorAPI('/packages', { query: { name: mirrorDetail.name, q: query } })).data;
            if (search !== mirrorPinSearch) return;
            const names = [...new Set(packages.map(p => p.name))];
            found.innerHTML = names.length
                ? names.map(name => `<button type="button" class="btn btn-sm" data-pin-add="${escapeHtml(name)}">${escapeHtml(name)}</button>`).join('')
                : `<p class="mirror-sub">${mirrorText('mirrors.pins.no_match')}</p>`;
            announce(names.length ? t('ui.filter_results', { n: names.length }) : t('mirrors.pins.no_match'));
        } catch (error) {
            if (search === mirrorPinSearch) found.innerHTML = `<div class="alert alert-error mirror-message">${escapeHtml(error.message)}</div>`;
        }
    }, 250);
}

function addMirrorPin(name) {
    const search = mirrorEl('mirror-pin-form').elements.search;
    if (!mirrorPinForm.packages.some(p => p.name === name)) {
        const pkg = { name };
        mirrorPinForm.packages.push(pkg);
        renderMirrorPinPackages();
        loadMirrorVersions(pkg);
    }
    search.value = '';
    searchMirrorPackages('');
    showMirrorPinResult('');
    search.focus();
}

function mirrorProblem(problem) {
    return t(`mirrors.pins.problem_${problem.kind}`, { package: problem.package, version: problem.version, needs: problem.needs, because: problem.because });
}

function describeMirrorReport(report) {
    const problems = report.problems || [];
    const lines = [];
    if (problems.length) {
        const more = problems.length - MIRROR_PIN_SHOWN;
        lines.push(`<div class="alert alert-warning"><strong>${mirrorText('mirrors.pins.problems', { count: mirrorNumber(problems.length) })}</strong>
            <ul class="mirror-problems">${problems.slice(0, MIRROR_PIN_SHOWN).map(problem => `<li>${escapeHtml(mirrorProblem(problem))}</li>`).join('')}${more > 0 ? `<li>${mirrorText('mirrors.pins.more', { count: mirrorNumber(more) })}</li>` : ''}</ul></div>`);
    }
    (report.notes || []).forEach(note => lines.push(`<p class="alert alert-info">${escapeHtml(note)}</p>`));
    if (report.unchecked) lines.push(`<p class="alert alert-info">${mirrorText('mirrors.pins.unchecked', { count: mirrorNumber(report.unchecked) })}</p>`);
    return lines.join('');
}

async function saveMirrorPins(event) {
    event.preventDefault();
    const form = mirrorPinForm;
    const mode = event.submitter?.dataset.pinMode || '';
    const fields = mirrorEl('mirror-pin-form').elements;
    const buttons = [...mirrorEl('mirror-pin-form').querySelectorAll('.mirror-buttons button[type="submit"]')];
    const channels = [...mirrorEl('mirror-pin-channels').querySelectorAll('input:checked')].map(input => input.value);
    const body = {
        kind: form.kind, channels, note: fields.note.value.trim(),
        packages: form.packages.map(({ name, version }) => ({ name, version })),
        complete: mode === 'complete', check: mode === 'complete', force: mode === 'force',
    };
    buttons.forEach(button => { button.disabled = true; });
    const actions = !mirrorEl('mirror-pin-complete').hidden;
    showMirrorPinResult(`<p class="mirror-sub">${mirrorText('mirrors.pins.working')}</p>`, actions);
    try {
        const report = (await mirrorAPI('/pins', { method: 'POST', query: { name: mirrorDetail.name }, body })).data;
        if (form !== mirrorPinForm) return;
        if (body.check) {
            form.packages = report.packages;
            renderMirrorPinPackages();
            showMirrorPinResult(`<p class="alert alert-info">${mirrorText('mirrors.pins.completed')}</p>${describeMirrorReport(report)}`, report.problems.length > 0);
            return;
        }
        closeModal('mirror-pin-modal');
        if (form.kind === 'approve') closeModal('mirror-compare-modal');
        showNotification(t('mirrors.pins.saved'), 'success');
        report.notes.forEach(note => showNotification(note, 'info'));
        await loadMirrors();
    } catch (error) {
        if (form !== mirrorPinForm) return;
        const problems = error.data?.problems;
        showMirrorPinResult(problems ? describeMirrorReport(error.data) : `<div class="alert alert-error mirror-message">${escapeHtml(error.message)}</div>`, !!problems);
    } finally {
        buttons.forEach(button => { button.disabled = false; });
        renderMirrorPinPackages();
    }
}

function updateMirrorApprovals() {
    const button = mirrorEl('mirror-compare-approve');
    button.textContent = t('mirrors.pins.approve_selected', { count: mirrorNumber(mirrorApprovals.size) });
    button.disabled = !mirrorApprovals.size;
}

function resetMirrorApprovals(channel) {
    mirrorApprovals = new Map();
    mirrorEl('mirror-compare-pick').hidden = !channel;
    mirrorEl('mirror-compare-pick').dataset.channel = channel || '';
    mirrorEl('mirror-compare-hint').textContent = channel ? t('mirrors.pins.approve_hint', { channel }) : '';
    updateMirrorApprovals();
}

function mirrorApprovalBox(change) {
    if (change.kind === 'removed') return '';
    return `<input type="checkbox" class="mirror-follow" data-approve="${escapeHtml(change.name)}" data-version="${escapeHtml(change.to)}" ${mirrorApprovals.has(change.name) ? 'checked' : ''} aria-label="${mirrorText('mirrors.pins.select', { package: change.name })}">`;
}

Object.assign(mirrorActions, {
    hold: () => openMirrorPinForm('hold', {}),
    unpin: button => runMirrorAction(() => mirrorForced(force => mirrorAPI('/pins', { method: 'DELETE', query: { name: mirrorDetail.name, channel: button.dataset.channel, package: button.dataset.package, force } }))),
    follow: button => runMirrorAction(async () => {
        let result;
        for (const channel of button.dataset.channels.split(' ')) {
            result = await mirrorAPI('/channels', { method: 'POST', query: { name: mirrorDetail.name }, body: { channel, follow: true } });
        }
        return result;
    }),
    'promote-anyway': button => runMirrorAction(() => mirrorAPI('/promote', { method: 'POST', query: { name: mirrorDetail.name }, body: { channel: button.dataset.channel, snapshot: 'latest', force: true } })),
});

function setupMirrorPins() {
    const form = mirrorEl('mirror-pin-form');
    form.addEventListener('submit', saveMirrorPins);
    form.elements.search.addEventListener('input', event => searchMirrorPackages(event.target.value));
    form.elements.search.addEventListener('keydown', event => {
        if (event.key !== 'Enter') return;
        event.preventDefault();
        mirrorEl('mirror-pin-found').querySelector('[data-pin-add]')?.click();
    });
    form.addEventListener('click', event => {
        const button = event.target.closest('[data-pin-add], [data-pin-remove]');
        if (!button) return;
        if (button.dataset.pinAdd) {
            addMirrorPin(button.dataset.pinAdd);
            return;
        }
        mirrorPinForm.packages.splice(Number(button.dataset.pinRemove), 1);
        showMirrorPinResult('');
        renderMirrorPinPackages();
        form.elements[mirrorPinForm.kind === 'hold' ? 'search' : 'note'].focus();
    });
    form.addEventListener('change', event => {
        if (event.target.dataset.pinVersion) mirrorPinForm.packages[event.target.dataset.pinVersion].version = event.target.value;
        if (event.target.dataset.pinVersion || event.target.name === 'channel') showMirrorPinResult('');
    });
    mirrorEl('mirror-compare-table').addEventListener('change', event => {
        const { approve, version } = event.target.dataset;
        if (!approve) return;
        if (event.target.checked) mirrorApprovals.set(approve, version);
        else mirrorApprovals.delete(approve);
        updateMirrorApprovals();
    });
    mirrorEl('mirror-compare-approve').addEventListener('click', () => {
        openMirrorPinForm('approve', { packages: [...mirrorApprovals].map(([name, version]) => ({ name, version })), channels: [mirrorEl('mirror-compare-pick').dataset.channel] });
    });
}

setupMirrorPins();
