let answerFile = null;

function setupInFile() {
    return Boolean(answerFile?.hosting);
}

function hostSetupForm(inFile) {
    const setup = installEl('dp-setup');
    if (inFile) installEl('answer-settings-form').append(setup);
    else installEl('dp-san-select').closest('.form-group').before(setup);
    installEl('dp-setup-profile-tools').hidden = inFile;
    installEl('dp-setup-image-any').hidden = inFile;
    installEl('dp-setup-preview').hidden = true;
    installEl('dp-setup-future').hidden = inFile || installEl('dp-setup-future').hidden;
    if (answerFile) answerFile.hosting = inFile;
}

function showAnswerView(view) {
    selectSubtab(installEl('answer-tabs'), tab => tab.id === `answer-${view}-tab`);
    installEl('answer-settings').hidden = view !== 'settings';
    installEl('answer-raw').hidden = view !== 'raw';
    answerFile.view = view;
    installEl('autoinstall-editor-preview-btn').style.display = answerFile.saved && view === 'raw' ? 'inline-block' : 'none';
}

function answerEdited() {
    return installEl('autoinstall-editor-content').value !== answerFile.generated;
}

function updateAnswerNotes() {
    const secrets = installEl('answer-secrets');
    secrets.hidden = !answerFile.secrets;
    secrets.textContent = answerFile.secrets ? t(`answer.secrets_${answerFile.secrets}`) : '';
    installEl('answer-edited').hidden = !answerFile.state || !answerEdited();
    installEl('answer-firmware-group').hidden = installEl('dp-setup-system').value !== 'windows';
}

function fillAnswerImages(selected) {
    const locked = answerFile.saved && answerFile.distro;
    const list = installOptions.images.filter(image => !locked || image.distro === locked);
    if (selected && !list.some(image => image.filename === selected)) list.push({ filename: selected, name: selected });
    fillChoices('answer-image', [{ value: '', label: t('answer.image_choose') }, ...list.map(image => ({ value: image.filename, label: image.name }))], selected || '');
}

async function openAnswerFile({ file = null, data = null, setup = null, copyFrom = null, image = '', onSave = null, dirty = false }) {
    answerFile = {
        saved: Boolean(file), distro: file?.distro || '', state: data?.state || '', secrets: data?.secrets || '',
        generated: null, dirty, onSave, hosting: false, view: 'raw',
    };
    const editable = !file || Boolean(data?.setup);
    installEl('answer-settings-form').hidden = !editable;
    installEl('answer-image-group').hidden = !editable;
    installEl('answer-no-settings').hidden = editable;
    installEl('answer-no-settings').textContent = data?.settings_error || t('answer.no_settings');
    hideAnswerConflicts();
    if (editable) {
        hostSetupForm(true);
        await fillSetupForm(setup ? { id: copyFrom, setup } : data?.setup ? { id: null, setup: data.setup } : null, true);
        setupCopyFrom = copyFrom;
        fillAnswerImages(data?.image_filename || image);
        installEl('answer-firmware').value = data?.firmware || 'uefi';
        updateSetupForm();
    }
    if (data?.state && !data.edited) answerFile.generated = data.content;
    updateAnswerNotes();
    if (!editable) installEl('answer-firmware-group').hidden = true;
    showAnswerView(editable ? 'settings' : 'raw');
}

function answerFileClosed() {
    if (!answerFile) return;
    if (answerFile.hosting) hostSetupForm(false);
    answerFile = null;
    updateSetupForm();
}

function hideAnswerConflicts() {
    installEl('answer-conflicts').hidden = true;
}

function showAnswerConflicts(conflicts) {
    const block = (label, text) => `<div><strong>${escapeHtml(t(label))}</strong><pre class="setup-preview" tabindex="0">${escapeHtml(text || t('answer.nothing'))}</pre></div>`;
    installEl('answer-conflict-list').innerHTML = conflicts.map(conflict => `<div class="setup-grid">${block('answer.yours', conflict.edits)}${block('answer.from_settings', conflict.settings)}</div>`).join('');
    installEl('answer-conflicts').hidden = false;
    installEl('answer-conflicts').focus();
}

async function buildAnswerFile(prefer = '') {
    const content = installEl('autoinstall-editor-content');
    const required = [...document.querySelectorAll('#answer-settings [required]')].find(field => !field.disabled && isShown(field) && !field.value.trim());
    if (!installEl('answer-image').value || required) {
        const field = required || installEl('answer-image');
        showAnswerView('settings');
        showFieldError(field, t('form.field_required'));
        field.focus();
        return null;
    }
    if (!answerFile.state && content.value.trim() && !confirm(t('answer.replace_confirm'))) return null;
    let result;
    try {
        result = await installAPI(`/autoinstall-files/build${!answerFile.state && setupCopyFrom ? `?copy_from=${setupCopyFrom}` : ''}`, {
            setup: readSetupForm(), image_filename: installEl('answer-image').value, firmware: installEl('answer-firmware').value,
            content: content.value, state: answerFile.state, prefer,
        });
    } catch (_) {
        result = { success: false, error: t('install.request_failed') };
    }
    if (!result.success) {
        showAlert(result.error, 'error');
        return null;
    }
    return result.data;
}

async function applyAnswerSettings(prefer = '') {
    if (!answerFile.dirty) return true;
    const built = await buildAnswerFile(prefer);
    if (!built) return false;
    if (built.conflicts?.length && !prefer) {
        showAnswerView('raw');
        showAnswerConflicts(built.conflicts);
        return false;
    }
    hideAnswerConflicts();
    installEl('autoinstall-editor-content').value = built.content;
    Object.assign(answerFile, { state: built.state, secrets: built.secrets || '', generated: built.edited ? null : built.content, dirty: false });
    const image = installEl('answer-image').value;
    const firmware = built.firmware || 'uefi';
    await fillSetupForm({ id: null, setup: built.setup }, true);
    setupCopyFrom = null;
    installEl('answer-image').value = image;
    installEl('answer-firmware').value = firmware;
    updateSetupForm();
    if (!answerFile.saved) {
        installEl('autoinstall-editor-distro').value = built.distro;
        const name = installEl('autoinstall-editor-filename');
        name.value = (name.value.trim() || 'answers').replace(/\.[a-z]+$/i, '') + built.extension;
    }
    updateAnswerNotes();
    return true;
}

async function showAnswerRaw() {
    if (!await applyAnswerSettings()) return;
    showAnswerView('raw');
}

async function chooseAnswerSide(prefer) {
    if (!await applyAnswerSettings(prefer)) return;
    showAnswerView('raw');
    installEl('autoinstall-editor-content').focus();
}

async function editProfileAsFile() {
    const image = installEl('dp-image-select').value;
    if (!image) {
        showFieldError(installEl('dp-image-select'), t('form.field_required'));
        installEl('dp-image-select').focus();
        return;
    }
    const setup = readSetupForm();
    const passwords = setup.accounts.map(account => account.password);
    const key = setup.product_key;
    const copyFrom = setupCopyFrom;
    const name = document.querySelector('#deployment-profile-form [name="name"]').value.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
    await showAutoInstallFileEditor(null, {
        setup, copyFrom, image, dirty: true,
        onSave: async path => {
            await populateAutoInstallFileDropdown('dp-autoinstall-select', path);
            installEl('dp-method-file').checked = true;
            updateSetupForm();
            showAlert(t('answer.profile_uses_file', { file: path }), 'success');
        },
    });
    installEl('autoinstall-editor-filename').value = name;
    document.querySelectorAll('#dp-setup-accounts [data-account="password"]').forEach((input, i) => { input.value = passwords[i] || ''; });
    installEl('dp-setup-key').value = key;
    await showAnswerRaw();
}

document.addEventListener('DOMContentLoaded', () => {
    installEl('answer-settings-tab').addEventListener('click', () => { updateAnswerNotes(); hideAnswerConflicts(); showAnswerView('settings'); });
    installEl('answer-raw-tab').addEventListener('click', showAnswerRaw);
    const changed = event => {
        if (!answerFile) return;
        answerFile.dirty = true;
        if (event.target.matches('#answer-image, #dp-setup-system')) {
            updateSetupForm();
            updateAnswerNotes();
            if (!answerFile.saved && setupImage()) installEl('autoinstall-editor-distro').value = setupImage().distro;
        }
    };
    installEl('answer-settings').addEventListener('input', changed);
    installEl('answer-settings').addEventListener('change', event => {
        changed(event);
        if (event.target.matches('#dp-setup-disk-choice')) updateSetupForm();
    });
    installEl('answer-settings').addEventListener('click', event => {
        if (answerFile && event.target.closest('#dp-setup-add-account, [data-remove-account]')) answerFile.dirty = true;
    });
    installEl('answer-keep-edits').addEventListener('click', () => chooseAnswerSide('edits'));
    installEl('answer-use-settings').addEventListener('click', () => chooseAnswerSide('settings'));
    installEl('dp-setup-edit-file').addEventListener('click', editProfileAsFile);
});
