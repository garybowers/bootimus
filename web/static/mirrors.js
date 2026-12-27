let mirrorList = [];
let mirrorDetail = null;
let mirrorPresetList = [];
let mirrorTimer = null;
let mirrorEditing = null;
let mirrorCompareChanges = null;

const MIRROR_SCHEDULES = { manual: '', daily: '0 3 * * *', weekly: '0 3 * * 1' };

const MIRROR_FORMATS = {
    pacman: { repositories: 'mirrors.form.repos_pacman', placeholder: 'core\nextra' },
    apt: { repositories: 'mirrors.form.repos_apt', placeholder: 'trixie\ntrixie-updates' },
    rpm: { repositories: 'mirrors.form.repos_rpm', placeholder: 'releases/44/Everything/{arch}/os\nupdates/44/Everything/{arch}' },
};

function mirrorEl(id) {
    return document.getElementById(id);
}

function mirrorText(key, params) {
    return escapeHtml(t(key, params));
}

function mirrorBytes(bytes) {
    if (!bytes) return '0 B';
    const units = ['B', 'kB', 'MB', 'GB', 'TB'];
    const i = Math.min(units.length - 1, Math.floor(Math.log10(bytes) / 3));
    return `${(bytes / 1000 ** i).toLocaleString(currentLanguage(), { maximumFractionDigits: i ? 1 : 0 })} ${units[i]}`;
}

function mirrorNumber(value) {
    return Number(value || 0).toLocaleString(currentLanguage());
}

function mirrorDate(value) {
    return value ? new Date(value).toLocaleString(currentLanguage(), { dateStyle: 'medium', timeStyle: 'short' }) : '-';
}

async function mirrorAPI(path, { method = 'GET', query = {}, body } = {}) {
    const params = new URLSearchParams(Object.entries(query).filter(([, value]) => value !== undefined));
    const options = { method };
    if (body !== undefined) {
        options.headers = { 'Content-Type': 'application/json' };
        options.body = JSON.stringify(body);
    }
    const response = await authFetch(`${API_BASE}/mirrors${path}${params.size ? `?${params}` : ''}`, options);
    const result = await response.json();
    if (!result.success) throw new Error(result.error || t('mirrors.request_failed'));
    return result;
}

function mirrorTabOpen() {
    return mirrorEl('mirrors-tab').classList.contains('active');
}

async function loadMirrors() {
    clearTimeout(mirrorTimer);
    const open = mirrorDetail?.name;
    try {
        if (open) {
            const detail = (await mirrorAPI('/detail', { query: { name: open } })).data;
            if (mirrorDetail?.name !== open) return;
            const settled = mirrorDetail.sync?.state === 'running' && detail.sync.state !== 'running';
            mirrorDetail = detail;
            renderMirrorDetail();
            if (settled) announceMirrorResult(detail);
        } else {
            mirrorList = (await mirrorAPI('')).data;
            if (!mirrorDetail) renderMirrorList();
        }
    } catch (error) {
        const target = open ? 'mirror-detail-error' : 'mirrors-table';
        mirrorEl(target).innerHTML = `<p class="alert alert-error">${escapeHtml(error.message)}</p>`;
    }
    const running = mirrorDetail ? mirrorDetail.sync?.state === 'running' : mirrorList.some(m => m.sync.state === 'running');
    if (running && mirrorTabOpen()) mirrorTimer = setTimeout(loadMirrors, 2000);
}

function announceMirrorResult(mirror) {
    const ok = mirror.sync.state === 'ok';
    showNotification(`${mirror.name}: ${ok ? t('mirrors.state.ok') : mirror.sync.message}`, ok ? 'success' : 'error');
}

function mirrorStateBadge(mirror) {
    const state = mirror.sync.state || 'never';
    const classes = { ok: 'badge-success', running: 'badge-info', failed: 'badge-danger', cancelled: 'badge-warning', interrupted: 'badge-warning', never: 'badge-disabled' };
    const off = mirror.enabled ? '' : ` <span class="badge badge-disabled">${mirrorText('mirrors.disabled')}</span>`;
    return `<span class="badge ${classes[state] || 'badge-info'}">${mirrorText(`mirrors.state.${state}`)}</span>${off}`;
}

function mirrorProgress(sync) {
    if (sync.state !== 'running') return '';
    const percent = sync.bytes_total ? Math.min(100, Math.floor(sync.bytes_done / sync.bytes_total * 100)) : 0;
    const label = sync.files_total
        ? t('mirrors.progress', { done: mirrorBytes(sync.bytes_done), total: mirrorBytes(sync.bytes_total), files: mirrorNumber(sync.files_done), count: mirrorNumber(sync.files_total) })
        : t('mirrors.reading');
    return `<div class="mirror-progress"><div class="progress-bar progress-bar-lg" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${percent}" aria-label="${mirrorText('mirrors.state.running')}"><div class="progress-fill" style="width: ${percent}%"></div></div><div class="progress-text">${escapeHtml(label)}</div></div>`;
}

function mirrorSchedule(value) {
    if (!value) return t('mirrors.schedule.manual');
    if (value === MIRROR_SCHEDULES.daily) return t('mirrors.schedule.daily');
    if (value === MIRROR_SCHEDULES.weekly) return t('mirrors.schedule.weekly');
    return value;
}

function mirrorButton(action, key, data = {}, classes = '') {
    const attributes = Object.entries(data).map(([name, value]) => ` data-${name}="${escapeHtml(value)}"`).join('');
    return `<button type="button" class="btn btn-sm ${classes}" data-mirror-action="${action}"${attributes}>${mirrorText(key)}</button>`;
}

function mirrorSyncButton(mirror) {
    return mirror.sync.state === 'running'
        ? mirrorButton('cancel', 'mirrors.stop', { name: mirror.name }, 'admin-only')
        : mirrorButton('sync', 'mirrors.sync', { name: mirror.name }, 'btn-primary admin-only');
}

function mirrorTable(headings, rows) {
    return `<div class="table-scroll"><table><thead><tr>${headings.map(key => `<th>${key ? mirrorText(key) : ''}</th>`).join('')}</tr></thead><tbody>${rows.join('')}</tbody></table></div>`;
}

function renderMirrorList() {
    mirrorEl('mirrors-list-view').hidden = false;
    mirrorEl('mirrors-detail-view').hidden = true;
    const container = mirrorEl('mirrors-table');
    if (!mirrorList.length) {
        container.innerHTML = `<p class="mirror-empty">${mirrorText('mirrors.empty')}</p>`;
        return;
    }
    container.innerHTML = mirrorTable(['mirrors.name', 'mirrors.state', 'mirrors.channels', 'mirrors.last_sync', 'mirrors.schedule', 'mirrors.disk', 'mirrors.actions'], mirrorList.map(mirror => `
        <tr>
            <td><button type="button" class="mirror-link" data-mirror-action="open" data-name="${escapeHtml(mirror.name)}">${escapeHtml(mirror.name)}</button><div class="mirror-sub">${escapeHtml(mirror.format)}</div></td>
            <td>${mirrorStateBadge(mirror)}${mirrorProgress(mirror.sync)}${mirror.sync.state === 'failed' ? `<div class="mirror-sub mirror-message">${escapeHtml(mirror.sync.message)}</div>` : ''}</td>
            <td>${mirror.channels.map(c => `<div>${escapeHtml(c.name)} <span class="mirror-sub">${c.snapshot_id ? `#${c.snapshot_id}` : mirrorText('mirrors.channel_empty')}</span></div>`).join('')}</td>
            <td>${escapeHtml(mirrorDate(mirror.sync.success_at))}</td>
            <td>${escapeHtml(mirrorSchedule(mirror.schedule))}</td>
            <td>${mirrorBytes(mirror.disk_bytes)}</td>
            <td class="mirror-actions">${mirrorSyncButton(mirror)}${mirrorButton('open', 'mirrors.manage', { name: mirror.name }, 'read-ok')}</td>
        </tr>`));
}

function mirrorSnapshotOptions(selected) {
    return mirrorDetail.snapshots.map(s => `<option value="${s.id}" ${s.id === selected ? 'selected' : ''}>#${s.id} (${escapeHtml(mirrorDate(s.created_at))})</option>`).join('');
}

function renderMirrorDetail() {
    const mirror = mirrorDetail;
    if (!mirror) return;
    const chosen = {};
    document.querySelectorAll('#mirror-channels select[data-chosen]').forEach(select => { chosen[select.dataset.channel] = Number(select.value); });
    mirrorEl('mirrors-list-view').hidden = true;
    mirrorEl('mirrors-detail-view').hidden = false;
    mirrorEl('mirror-detail-title').textContent = mirror.name;
    mirrorEl('mirror-detail-error').innerHTML = '';
    mirrorEl('mirror-detail-buttons').innerHTML = mirrorSyncButton(mirror)
        + mirrorButton('check', 'mirrors.check', {}, 'admin-only')
        + mirrorButton('edit', 'mirrors.edit', {}, 'admin-only')
        + mirrorButton('export', 'mirrors.export', {}, 'read-ok')
        + mirrorButton('prune', 'mirrors.prune', {}, 'admin-only')
        + mirrorButton('remove', 'mirrors.remove', {}, 'btn-danger admin-only');
    const facts = [
        ['mirrors.state', mirrorStateBadge(mirror)],
        ['mirrors.last_sync', escapeHtml(mirrorDate(mirror.sync.success_at))],
        ['mirrors.schedule', escapeHtml(mirrorSchedule(mirror.schedule))],
        ['mirrors.disk', mirrorBytes(mirror.disk_bytes)],
        ['mirrors.signatures', mirrorText(mirror.verify_signatures ? 'mirrors.signatures_on' : 'mirrors.signatures_off')],
        ['mirrors.upstream', mirror.upstreams.map(escapeHtml).join('<br>')],
        ['mirrors.contents', escapeHtml([mirror.repositories.join(', '), (mirror.components || []).join(', '), mirror.architectures.join(', ')].filter(Boolean).join(' · '))],
    ];
    mirrorEl('mirror-facts').innerHTML = facts.map(([key, value]) => `<div><dt>${mirrorText(key)}</dt><dd>${value}</dd></div>`).join('');
    mirrorEl('mirror-status').innerHTML = mirrorProgress(mirror.sync)
        + (['failed', 'interrupted', 'cancelled'].includes(mirror.sync.state) ? `<p class="alert alert-error mirror-message">${escapeHtml(mirror.sync.message)}</p>` : '')
        + mirror.warnings.map(warning => `<p class="alert alert-info">${escapeHtml(warning)}</p>`).join('');
    renderMirrorChannels(chosen);
    renderMirrorSnapshots();
}

function renderMirrorChannels(chosen) {
    const latest = mirrorDetail.snapshots[0]?.id;
    mirrorEl('mirror-channels').innerHTML = mirrorTable(['mirrors.channel', 'mirrors.snapshot', 'mirrors.moved', 'mirrors.follows', 'mirrors.release', 'mirrors.actions'], mirrorDetail.channels.map(channel => {
        const data = { channel: channel.name };
        const behind = latest && channel.snapshot_id && channel.snapshot_id !== latest;
        const release = mirrorDetail.snapshots.length
            ? `<div class="mirror-release admin-only"><select data-channel="${escapeHtml(channel.name)}"${chosen[channel.name] ? ' data-chosen="1"' : ''} aria-label="${mirrorText('mirrors.release_choose', { channel: channel.name })}">${mirrorSnapshotOptions(chosen[channel.name] || latest)}</select>${mirrorButton('promote', 'mirrors.promote', data, 'btn-primary')}</div>`
            : `<span class="mirror-sub">${mirrorText('mirrors.sync_first')}</span>`;
        return `<tr>
            <td><strong>${escapeHtml(channel.name)}</strong></td>
            <td>${channel.snapshot_id ? `#${channel.snapshot_id}` : mirrorText('mirrors.channel_empty')}${behind ? ` <span class="badge badge-warning">${mirrorText('mirrors.behind')}</span>` : ''}</td>
            <td>${escapeHtml(mirrorDate(channel.moved_at))}</td>
            <td><input type="checkbox" class="mirror-follow" data-mirror-follow="${escapeHtml(channel.name)}" ${channel.follow ? 'checked' : ''} ${isReadOnly() ? 'disabled' : ''} aria-label="${mirrorText('mirrors.follow_label', { channel: channel.name })}"></td>
            <td>${release}</td>
            <td class="mirror-actions">${mirrorButton('setup', 'mirrors.setup', data, 'read-ok')}${behind ? mirrorButton('compare', 'mirrors.compare', { from: channel.name, to: 'latest' }, 'read-ok') : ''}${channel.previous_id ? mirrorButton('rollback', 'mirrors.rollback', data, 'admin-only') : ''}${mirrorButton('delete-channel', 'mirrors.delete', data, 'admin-only')}</td>
        </tr>`;
    }));
}

function renderMirrorSnapshots() {
    const used = {};
    mirrorDetail.channels.forEach(c => { if (c.snapshot_id) (used[c.snapshot_id] ||= []).push(c.name); });
    const container = mirrorEl('mirror-snapshots');
    if (!mirrorDetail.snapshots.length) {
        container.innerHTML = `<p class="mirror-empty">${mirrorText('mirrors.no_snapshots')}</p>`;
        return;
    }
    container.innerHTML = mirrorTable(['mirrors.snapshot', 'mirrors.created', 'mirrors.packages', 'mirrors.size', 'mirrors.new', 'mirrors.used_by', 'mirrors.actions'], mirrorDetail.snapshots.map((snapshot, i) => {
        const older = mirrorDetail.snapshots[i + 1];
        return `<tr>
            <td>#${snapshot.id}</td>
            <td>${escapeHtml(mirrorDate(snapshot.created_at))}</td>
            <td>${mirrorNumber(snapshot.package_count)}</td>
            <td>${mirrorBytes(snapshot.bytes)}</td>
            <td>${mirrorBytes(snapshot.new_bytes)}</td>
            <td>${(used[snapshot.id] || []).map(name => `<span class="badge badge-info">${escapeHtml(name)}</span>`).join(' ') || '-'}</td>
            <td class="mirror-actions">${older ? mirrorButton('compare', 'mirrors.changes', { from: older.id, to: snapshot.id }, 'read-ok') : ''}${used[snapshot.id] ? '' : mirrorButton('delete-snapshot', 'mirrors.delete', { id: snapshot.id }, 'admin-only')}</td>
        </tr>`;
    }));
}

async function openMirror(name) {
    mirrorDetail = { name };
    await loadMirrors();
    if (mirrorDetail && !mirrorDetail.id) {
        mirrorDetail = null;
        showNotification(t('mirrors.request_failed'), 'error');
        await loadMirrors();
    }
    if (!topDialog()) focusPageHeading();
}

async function closeMirror() {
    mirrorDetail = null;
    await loadMirrors();
    focusPageHeading();
}

async function runMirrorAction(work, reload = true) {
    try {
        const result = await work();
        if (result?.message) showNotification(result.message, 'success');
    } catch (error) {
        showNotification(error.message, 'error');
    }
    if (reload) await loadMirrors();
}

const mirrorActions = {
    open: button => openMirror(button.dataset.name),
    sync: button => runMirrorAction(() => mirrorAPI('/sync', { method: 'POST', query: { name: button.dataset.name } })),
    cancel: button => runMirrorAction(() => mirrorAPI('/sync/cancel', { method: 'POST', query: { name: button.dataset.name } })),
    check: button => checkMirror(button),
    edit: () => showMirrorForm(mirrorDetail),
    export: () => runMirrorAction(exportMirror, false),
    prune: () => runMirrorAction(() => mirrorAPI('/prune', { method: 'POST', query: { name: mirrorDetail.name } })),
    remove: async () => {
        if (!confirm(t('mirrors.remove_confirm', { name: mirrorDetail.name, size: mirrorBytes(mirrorDetail.disk_bytes) }))) return;
        await runMirrorAction(async () => {
            const result = await mirrorAPI('', { method: 'DELETE', query: { name: mirrorDetail.name } });
            mirrorDetail = null;
            return result;
        });
    },
    promote: button => {
        const channel = button.dataset.channel;
        const select = [...document.querySelectorAll('#mirror-channels select[data-channel]')].find(s => s.dataset.channel === channel);
        delete select.dataset.chosen;
        return runMirrorAction(() => mirrorAPI('/promote', { method: 'POST', query: { name: mirrorDetail.name }, body: { channel, snapshot: select.value } }));
    },
    rollback: button => runMirrorAction(() => mirrorAPI('/rollback', { method: 'POST', query: { name: mirrorDetail.name }, body: { channel: button.dataset.channel } })),
    setup: button => showMirrorSetup(button.dataset.channel),
    compare: button => compareMirror(button.dataset.from, button.dataset.to),
    'delete-channel': async button => {
        const channel = button.dataset.channel;
        if (!confirm(t('mirrors.delete_channel_confirm', { channel }))) return;
        await runMirrorAction(() => mirrorAPI('/channels', { method: 'DELETE', query: { name: mirrorDetail.name, channel } }));
    },
    'delete-snapshot': async button => {
        const id = button.dataset.id;
        if (!confirm(t('mirrors.delete_snapshot_confirm', { id }))) return;
        await runMirrorAction(() => mirrorAPI('/snapshots', { method: 'DELETE', query: { name: mirrorDetail.name, id } }));
    },
};

function describeMirrorPlan(plan) {
    const lines = [t('mirrors.plan.size', { packages: mirrorNumber(plan.packages), size: mirrorBytes(plan.bytes) })];
    lines.push(plan.download_files
        ? t('mirrors.plan.download', { size: mirrorBytes(plan.download_bytes), files: mirrorNumber(plan.download_files), free: mirrorBytes(plan.free_bytes) })
        : t('mirrors.plan.nothing'));
    if (plan.changes) lines.push(t('mirrors.compare.summary', { changed: mirrorNumber(plan.changes.changed.length), added: mirrorNumber(plan.changes.added.length), removed: mirrorNumber(plan.changes.removed.length) }));
    if (!plan.fits) lines.push(t('mirrors.plan.no_space'));
    return `<div class="alert ${plan.fits ? 'alert-success' : 'alert-error'}">${lines.map(line => `<div>${escapeHtml(line)}</div>`).join('')}${(plan.notices || []).map(notice => `<div class="mirror-sub">${escapeHtml(notice)}</div>`).join('')}</div>`;
}

async function planMirror(target, button, request) {
    button.disabled = true;
    target.innerHTML = `<p class="mirror-sub" role="status">${mirrorText('mirrors.plan.working')}</p>`;
    try {
        target.innerHTML = describeMirrorPlan((await mirrorAPI('/plan', { method: 'POST', ...request })).data);
    } catch (error) {
        target.innerHTML = `<div class="alert alert-error mirror-message">${escapeHtml(error.message)}</div>`;
    } finally {
        button.disabled = false;
    }
}

function checkMirror(button) {
    return planMirror(mirrorEl('mirror-status'), button, { query: { name: mirrorDetail.name } });
}

function downloadMirrorPreset(name, preset) {
    const link = document.createElement('a');
    link.href = URL.createObjectURL(new Blob([JSON.stringify(preset, null, 2) + '\n'], { type: 'application/json' }));
    link.download = `${name}.json`;
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

async function exportMirror() {
    const name = mirrorDetail.name;
    downloadMirrorPreset(name, (await mirrorAPI('/export', { query: { name } })).data);
}

async function showMirrorSetup(channel) {
    try {
        const files = (await mirrorAPI('/client-config', { query: { name: mirrorDetail.name, channel } })).data;
        mirrorEl('mirror-setup-title').textContent = t('mirrors.setup_title', { name: mirrorDetail.name, channel });
        mirrorEl('mirror-setup-files').innerHTML = files.map((file, i) => `
            <section class="mirror-setup-file">
                <div class="mirror-setup-head"><code>${escapeHtml(file.path)}</code><button type="button" class="btn btn-sm read-ok" data-mirror-copy="${i}">${mirrorText('mirrors.copy')}</button></div>
                <pre>${escapeHtml(file.content)}</pre>
                <p class="mirror-sub">${escapeHtml(file.note || '')}</p>
            </section>`).join('');
        mirrorEl('mirror-setup-files').querySelectorAll('[data-mirror-copy]').forEach(button => {
            button.addEventListener('click', async () => {
                try {
                    await copyText(files[button.dataset.mirrorCopy].content);
                    showNotification(t('mirrors.copied'), 'success');
                } catch (_) {
                    showNotification(t('mirrors.copy_failed'), 'error');
                }
            });
        });
        openModal('mirror-setup-modal');
    } catch (error) {
        showNotification(error.message, 'error');
    }
}

async function compareMirror(from, to) {
    try {
        mirrorCompareChanges = (await mirrorAPI('/compare', { query: { name: mirrorDetail.name, from, to } })).data;
        const label = ref => /^\d+$/.test(ref) ? `#${ref}` : ref === 'latest' ? `#${mirrorDetail.snapshots[0].id}` : ref;
        mirrorEl('mirror-compare-title').textContent = t('mirrors.compare.title', { from: label(from), to: label(to) });
        mirrorEl('mirror-compare-filter').value = '';
        renderMirrorComparison();
        openModal('mirror-compare-modal');
    } catch (error) {
        showNotification(error.message, 'error');
    }
}

function renderMirrorComparison() {
    const changes = mirrorCompareChanges;
    if (!changes) return;
    const filter = mirrorEl('mirror-compare-filter').value.trim().toLowerCase();
    const limit = 500;
    const all = [['changed', 'badge-info'], ['added', 'badge-success'], ['removed', 'badge-danger']]
        .flatMap(([kind, badge]) => changes[kind].map(change => ({ ...change, kind, badge })))
        .filter(change => !filter || change.name.toLowerCase().includes(filter));
    const rows = all.slice(0, limit).map(change => `<tr>
        <td><span class="badge ${change.badge}">${mirrorText(`mirrors.compare.${change.kind}`)}</span></td>
        <td><strong>${escapeHtml(change.name)}</strong> <span class="mirror-sub">${escapeHtml(change.arch)}</span></td>
        <td>${escapeHtml(change.repo)}</td>
        <td>${escapeHtml(change.from || '-')}</td>
        <td>${escapeHtml(change.to || '-')}</td>
    </tr>`);
    mirrorEl('mirror-compare-summary').textContent = t('mirrors.compare.summary', { changed: mirrorNumber(changes.changed.length), added: mirrorNumber(changes.added.length), removed: mirrorNumber(changes.removed.length) });
    mirrorEl('mirror-compare-table').innerHTML = rows.length
        ? mirrorTable(['mirrors.compare.change', 'mirrors.compare.package', 'mirrors.compare.repository', 'mirrors.compare.before', 'mirrors.compare.after'], rows)
            + (all.length > limit ? `<p class="mirror-sub">${mirrorText('mirrors.compare.limited', { shown: mirrorNumber(limit), total: mirrorNumber(all.length) })}</p>` : '')
        : `<p class="mirror-empty">${mirrorText('mirrors.compare.none')}</p>`;
}

function mirrorForm() {
    return mirrorEl('mirror-form').elements;
}

function mirrorLines(value) {
    return value.split(/[\n,]/).map(line => line.trim()).filter(Boolean);
}

function fillMirrorForm(config) {
    const form = mirrorForm();
    form.format.value = config.format || 'apt';
    ['upstreams', 'repositories', 'components', 'architectures', 'key_urls', 'trusted_keys'].forEach(name => { form[name].value = (config[name] || []).join('\n'); });
    ['layout', 'keyring', 'keyring_package', 'client_key'].forEach(name => { form[name].value = config[name] || ''; });
    form.verify_signatures.checked = !!config.verify_signatures;
    form.allow_expired.checked = !!config.allow_expired;
    updateMirrorFormat();
}

function readMirrorForm() {
    const form = mirrorForm();
    const config = {
        name: form.name.value.trim(),
        preset: mirrorEditing ? mirrorEditing.preset : form.preset.value.replace(/^custom$/, ''),
        format: form.format.value,
        enabled: form.enabled.checked,
        verify_signatures: form.verify_signatures.checked,
        allow_expired: form.allow_expired.checked,
        schedule: form.schedule_kind.value === 'custom' ? form.schedule.value.trim() : MIRROR_SCHEDULES[form.schedule_kind.value],
    };
    ['upstreams', 'repositories', 'components', 'architectures', 'key_urls', 'trusted_keys'].forEach(name => { config[name] = mirrorLines(form[name].value); });
    ['layout', 'keyring', 'keyring_package', 'client_key'].forEach(name => { config[name] = form[name].value.trim(); });
    ['parallel', 'bandwidth_mbps', 'keep_snapshots', 'min_free_gb'].forEach(name => { config[name] = Number(form[name].value) || 0; });
    return config;
}

function updateMirrorFormat() {
    const format = mirrorForm().format.value;
    document.querySelectorAll('#mirror-form [data-mirror-format]').forEach(el => { el.hidden = el.dataset.mirrorFormat !== format; });
    mirrorEl('mirror-repositories-label').textContent = t(MIRROR_FORMATS[format].repositories);
    mirrorForm().repositories.placeholder = MIRROR_FORMATS[format].placeholder;
}

function updateMirrorScheduleField() {
    mirrorEl('mirror-schedule-custom').hidden = mirrorForm().schedule_kind.value !== 'custom';
}

function chooseMirrorPreset() {
    const form = mirrorForm();
    const preset = mirrorPresetList.find(p => p.id === form.preset.value);
    mirrorEl('mirror-preset-notes').textContent = preset ? [preset.size_hint, preset.notes].filter(Boolean).join('. ') : t('mirrors.form.custom_help');
    fillMirrorForm(preset || {});
    if (preset || !form.name.value) form.name.value = preset ? preset.id : '';
    mirrorEl('mirror-advanced').open = !preset;
}

async function showMirrorForm(mirror) {
    mirrorEditing = mirror || null;
    const form = mirrorForm();
    mirrorEl('mirror-form').reset();
    mirrorEl('mirror-form-result').innerHTML = '';
    mirrorEl('mirror-form-title').textContent = mirror ? t('mirrors.edit_title', { name: mirror.name }) : t('mirrors.add');
    mirrorEl('mirror-preset-group').hidden = !!mirror;
    form.name.disabled = !!mirror;
    form.format.disabled = !!mirror;
    if (mirror) {
        form.name.value = mirror.name;
        form.enabled.checked = mirror.enabled;
        ['parallel', 'bandwidth_mbps', 'keep_snapshots', 'min_free_gb'].forEach(name => { form[name].value = mirror[name]; });
        const kind = Object.keys(MIRROR_SCHEDULES).find(key => MIRROR_SCHEDULES[key] === mirror.schedule);
        form.schedule_kind.value = kind || 'custom';
        form.schedule.value = mirror.schedule;
        fillMirrorForm(mirror);
        mirrorEl('mirror-advanced').open = false;
    } else {
        try {
            mirrorPresetList = (await mirrorAPI('/presets')).data;
        } catch (error) {
            showNotification(error.message, 'error');
            return;
        }
        const groups = Map.groupBy ? Map.groupBy(mirrorPresetList, p => p.profile_name) : mirrorPresetList.reduce((map, p) => map.set(p.profile_name, [...(map.get(p.profile_name) || []), p]), new Map());
        form.preset.innerHTML = [...groups].map(([name, presets]) => `<optgroup label="${escapeHtml(name)}">${presets.map(p => `<option value="${escapeHtml(p.id)}">${escapeHtml(p.name)}</option>`).join('')}</optgroup>`).join('')
            + `<option value="custom">${mirrorText('mirrors.form.custom')}</option>`;
        chooseMirrorPreset();
    }
    updateMirrorScheduleField();
    openModal('mirror-form-modal');
    form[mirror ? 'upstreams' : 'preset'].focus();
}

async function importMirrorPreset(input) {
    const file = input.files[0];
    if (!file) return;
    try {
        const preset = JSON.parse(await file.text());
        if (!preset || !MIRROR_FORMATS[preset.format]) throw new Error();
        const form = mirrorForm();
        form.preset.value = 'custom';
        fillMirrorForm(preset);
        form.name.value = preset.id || '';
        mirrorEl('mirror-preset-notes').textContent = preset.notes || '';
        mirrorEl('mirror-advanced').open = true;
    } catch (error) {
        showNotification(t('mirrors.form.import_failed'), 'error');
    }
    input.value = '';
}

async function saveMirror(event) {
    event.preventDefault();
    const config = readMirrorForm();
    const submit = event.submitter;
    if (submit) submit.disabled = true;
    try {
        const result = mirrorEditing
            ? await mirrorAPI('', { method: 'PUT', query: { name: mirrorEditing.name }, body: config })
            : await mirrorAPI('', { method: 'POST', body: config });
        closeModal('mirror-form-modal');
        showNotification(result.message, 'success');
        await openMirror(mirrorEditing ? mirrorEditing.name : result.data.name);
    } catch (error) {
        mirrorEl('mirror-form-result').innerHTML = `<div class="alert alert-error" role="alert">${escapeHtml(error.message)}</div>`;
    } finally {
        if (submit) submit.disabled = false;
    }
}

function setupMirrors() {
    const tab = mirrorEl('mirrors-tab');
    tab.addEventListener('click', event => {
        const button = event.target.closest('[data-mirror-action]');
        if (button) mirrorActions[button.dataset.mirrorAction]?.(button);
    });
    tab.addEventListener('change', event => {
        if (event.target.dataset.channel) event.target.dataset.chosen = '1';
        const channel = event.target.dataset.mirrorFollow;
        if (channel) runMirrorAction(() => mirrorAPI('/channels', { method: 'POST', query: { name: mirrorDetail.name }, body: { channel, follow: event.target.checked } }));
    });
    mirrorEl('mirror-channel-form').addEventListener('submit', event => {
        event.preventDefault();
        const input = event.target.elements.channel;
        runMirrorAction(async () => {
            const result = await mirrorAPI('/channels', { method: 'POST', query: { name: mirrorDetail.name }, body: { channel: input.value.trim(), follow: false } });
            input.value = '';
            return result;
        });
    });
    const form = mirrorEl('mirror-form');
    form.addEventListener('submit', saveMirror);
    form.elements.preset.addEventListener('change', chooseMirrorPreset);
    form.elements.format.addEventListener('change', updateMirrorFormat);
    form.elements.schedule_kind.addEventListener('change', updateMirrorScheduleField);
    form.elements.import_file.addEventListener('change', event => importMirrorPreset(event.target));
    mirrorEl('mirror-form-check').addEventListener('click', event => {
        planMirror(mirrorEl('mirror-form-result'), event.currentTarget, { query: { name: mirrorEditing?.name }, body: readMirrorForm() });
    });
    mirrorEl('mirror-compare-filter').addEventListener('input', renderMirrorComparison);
    document.querySelector('.sidebar-nav .nav-item[data-tab="mirrors"]').addEventListener('click', closeMirror);
    mirrorEl('lang-select').addEventListener('change', () => {
        if (!mirrorTabOpen()) return;
        if (mirrorDetail) renderMirrorDetail();
        else renderMirrorList();
    });
}

setupMirrors();
