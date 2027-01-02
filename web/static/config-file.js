let configImport = null;

const CONFIG_ACTION_SIGNS = { add: '+', change: '~', delete: '−' };

async function exportConfiguration() {
    const btn = document.getElementById('config-export-btn');
    const withFiles = document.getElementById('config-export-auto-install').checked;
    btn.disabled = true;
    try {
        const res = await authFetch(`${API_BASE}/config/export${withFiles ? '?auto_install=true' : ''}`);
        if (!res.ok) throw new Error((await res.json()).error);
        await saveResponse(res, 'bootimus-export.yaml');
    } catch (err) {
        showAlert(t('config.export_failed', { error: err.message }), 'error');
    } finally {
        btn.disabled = false;
    }
}

async function reviewConfigurationImport() {
    const input = document.getElementById('config-import-file');
    const btn = document.getElementById('config-review-btn');
    const file = input.files[0];
    if (!file) {
        showFieldError(input, t('config.choose_first'));
        return;
    }
    btn.disabled = true;
    try {
        configImport = { name: file.name, content: new Blob([await file.arrayBuffer()]), request: 0 };
        document.getElementById('config-import-prune').checked = false;
        const outcome = await sendConfiguration('/preview', {});
        showConfigurationOutcome(outcome);
        btn.disabled = false;
        btn.focus();
        openModal('config-import-modal');
    } catch (err) {
        showAlert(t('config.import_failed', { error: err.message }), 'error');
    } finally {
        btn.disabled = false;
    }
}

async function sendConfiguration(action, params) {
    const form = new FormData();
    form.append('config', configImport.content, configImport.name);
    const query = new URLSearchParams(params).toString();
    const res = await authFetch(`${API_BASE}/config/import${action}${query ? '?' + query : ''}`, { method: 'POST', body: form });
    const data = await res.json();
    if (data.success) return { result: data.data };
    if (data.data && data.data.problems) return { problems: data.data.problems };
    const err = new Error(data.error);
    err.status = res.status;
    throw err;
}

function configImportParams() {
    return document.getElementById('config-import-prune').checked ? { prune: 'true' } : {};
}

async function configImportPruneChanged() {
    await refreshConfigurationPreview('');
}

async function refreshConfigurationPreview(message) {
    const apply = document.getElementById('config-import-apply');
    const current = configImport;
    const request = ++current.request;
    apply.disabled = true;
    try {
        const outcome = await sendConfiguration('/preview', configImportParams());
        if (current !== configImport || request !== current.request) return;
        showConfigurationOutcome(outcome);
        if (message) showAlert(message, 'error');
    } catch (err) {
        if (current !== configImport || request !== current.request) return;
        showAlert(t('config.import_failed', { error: err.message }), 'error');
    }
}

async function applyConfigurationImport() {
    const apply = document.getElementById('config-import-apply');
    const prune = document.getElementById('config-import-prune');
    const current = configImport;
    apply.disabled = true;
    prune.disabled = true;
    try {
        const outcome = await sendConfiguration('', { ...configImportParams(), revision: current.result.revision });
        if (current !== configImport) return;
        showConfigurationOutcome(outcome);
        if (outcome.result) {
            document.getElementById('config-import-file').value = '';
            document.getElementById('config-import-close').focus();
            loadStats();
            loadClients();
            loadImages();
            loadHousekeeping();
        }
    } catch (err) {
        if (err.status === 409) {
            await refreshConfigurationPreview(t('config.changed_since'));
        } else {
            apply.disabled = false;
            showAlert(t('config.import_failed', { error: err.message }), 'error');
        }
    } finally {
        prune.disabled = false;
    }
}

function showConfigurationOutcome({ result, problems }) {
    const element = id => document.getElementById('config-import-' + id);
    configImport.result = result;
    const count = action => result.changes.filter(change => change.action === action).length;
    const open = !!result && !result.applied;
    const prune = element('prune').checked;

    if (problems) {
        element('summary').textContent = t('config.problems');
        element('changes').innerHTML = `<div class="config-section"><ul>${problems.map(renderConfigProblem).join('')}</ul></div>`;
        element('notes').innerHTML = '';
        element('kept').textContent = '';
    } else {
        const parts = [
            t('config.count_add', { n: count('add') }),
            t('config.count_change', { n: count('change') }),
            prune ? t('config.count_delete', { n: count('delete') }) : t('config.count_extra', { n: result.extra.length }),
        ];
        let summary = parts.join(' · ');
        if (result.applied) summary = t('config.applied');
        else if (!result.changes.length) summary = t('config.no_changes');
        element('summary').textContent = summary;
        element('changes').innerHTML = renderConfigChanges(result.changes);
        element('notes').innerHTML = renderConfigNotes(result.applied ? result.notes.filter(note => !WAITING_NOTES.includes(note.code)) : result.notes);
        element('kept').textContent = open && result.kept.length
            ? t('config.kept', { names: result.kept.map(item => item.name).join(', ') }) : '';
        element('prune-label').textContent = t('config.prune', { n: result.extra.length });
    }

    element('isos').dataset.waitingImages = result?.applied ? 'now' : 'later';
    renderWaitingImages();
    element('prune-group').hidden = !open || !result.extra.length;
    const apply = element('apply');
    apply.hidden = !open || !result.changes.length && !result.waiting;
    apply.disabled = false;
    if (!apply.hidden) {
        const deletes = count('delete');
        const label = result.changes.length ? 'config.apply' : 'config.apply_isos';
        apply.textContent = deletes ? t('config.apply_delete', { n: deletes }) : t(label);
        apply.classList.toggle('btn-danger', deletes > 0);
        apply.classList.toggle('btn-primary', deletes === 0);
    }
    element('close').textContent = t(apply.hidden ? 'common.close' : 'common.cancel');
}

function renderConfigProblem(problem) {
    const item = problem.item ? `<strong>${escapeHtml(problem.item)}</strong>: ` : '';
    return `<li>${item}${escapeHtml(problem.message)}</li>`;
}

function renderConfigChanges(changes) {
    const sections = new Map();
    for (const change of changes) {
        if (!sections.has(change.section)) sections.set(change.section, []);
        sections.get(change.section).push(change);
    }
    return [...sections].map(([section, items]) => `
        <section class="config-section">
            <h3>${escapeHtml(t('config.section.' + section))}</h3>
            <ul>${items.map(renderConfigChange).join('')}</ul>
        </section>`).join('');
}

function renderConfigChange(change) {
    const single = change.key === change.section;
    const name = single ? t('config.section.' + change.section) : change.name;
    const key = change.key !== change.name ? ` <small>${escapeHtml(change.key)}</small>` : '';
    const fields = (change.fields || []).map(renderConfigField).join('');
    return `<li><span class="config-action ${escapeHtml(change.action)}"><span aria-hidden="true">${CONFIG_ACTION_SIGNS[change.action] || ''}</span> ${escapeHtml(t('config.action.' + change.action))}</span>${escapeHtml(name)}${key}${fields ? `<ul>${fields}</ul>` : ''}</li>`;
}

function renderConfigField(field) {
    const value = text => text === '' ? t('config.empty') : text;
    const change = field.long
        ? escapeHtml(t('config.new_text'))
        : `${escapeHtml(value(field.from))} <span aria-hidden="true">→</span><span class="sr-only">${escapeHtml(t('config.becomes'))}</span> ${escapeHtml(value(field.to))}`;
    return `<li><code>${escapeHtml(field.field)}</code>: ${change}</li>`;
}

function renderConfigNotes(notes) {
    if (!notes.length) return '';
    const items = notes.map(note => `<li>${escapeHtml(t('config.note.' + (note.code === 'boot_password' && note.section === 'menu' ? 'boot_password_menu' : note.code), { name: note.name, detail: note.detail || '' }))}</li>`);
    return `<section class="config-section"><h3>${escapeHtml(t('config.attention'))}</h3><ul>${items.join('')}</ul></section>`;
}
