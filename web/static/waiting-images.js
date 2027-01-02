const WAITING_NOTES = ['image_missing', 'image_download', 'image_unfinished'];

function waitingImages() {
    return images.filter(image => image.pending);
}

function waitingJob(filename) {
    const found = ['image_download', 'imported_image', 'boot_files'].map(kind => jobFor(kind, filename)).filter(Boolean);
    return found.find(jobActive) || found.sort((a, b) => String(b.created_at).localeCompare(String(a.created_at)))[0];
}

function waitingImageHTML(image) {
    const missing = !!image.wanted_path;
    const place = escapeHtml(t('waiting.missing')).replace('{{path}}', `<code>${escapeHtml(image.wanted_path || '')}</code>`);
    const address = missing && !isReadOnly()
        ? `<label class="waiting-address"><span>${escapeHtml(t('waiting.address'))}</span><input type="url" class="form-control" value="${escapeHtml(image.source_url || '')}" placeholder="https://"></label>` : '';
    const sum = image.pending.sha256 ? `<div class="waiting-sum">SHA-256 <code>${escapeHtml(image.pending.sha256)}</code></div>` : '';
    return `
        <div><strong>${escapeHtml(image.name)}</strong>${image.name === image.filename ? '' : ` <small>${escapeHtml(image.filename)}</small>`}</div>
        <div>${missing ? place : escapeHtml(t('waiting.here'))}</div>
        ${sum}${address}
        <div class="waiting-status"></div>`;
}

function waitingStatusHTML(image, job) {
    if (job && jobActive(job)) {
        return `${jobBarHTML(job)}<span class="job-progress"></span>${job.state === 'queued' ? `<span>${escapeHtml(t('jobs.state.queued'))}</span>` : ''}${isReadOnly() ? '' : jobButtonHTML('cancel', job)}`;
    }
    const reason = !job || job.state === 'succeeded' || job.state === 'cancelled' ? '' : job.state === 'interrupted' ? t('jobs.interrupted_reason') : job.error;
    const button = (action, key) => `<button type="button" class="btn btn-sm" data-waiting-action="${action}" aria-label="${escapeHtml(`${t(key)}: ${image.name}`)}">${escapeHtml(t(key))}</button>`;
    const missing = !!image.wanted_path;
    const buttons = isReadOnly() ? '' : [
        button('start', missing ? 'images.download' : 'waiting.finish'),
        job?.details?.verification === 'mismatch' ? button('accept', 'waiting.accept') : '',
        missing ? button('check', 'waiting.check') : '',
    ].join('');
    return `${reason ? `<div class="waiting-error">${escapeHtml(reason)}</div>` : ''}<div class="waiting-buttons">${buttons}</div>`;
}

function renderWaitingImages() {
    const waiting = waitingImages();
    document.querySelectorAll('[data-waiting-images]').forEach(panel => {
        panel.hidden = !waiting.length || panel.dataset.waitingImages === 'later';
        if (panel.hidden) return;
        panel.querySelector('h3').textContent = fillJobText('waiting.title', { n: waiting.length });
        const list = panel.querySelector('ul');
        const all = panel.querySelector('[data-waiting-all]');
        all.hidden = isReadOnly() || waiting.length < 2;
        const existing = new Map([...list.children].map(item => [item.dataset.filename, item]));
        keepJobFocus(list, panel.querySelector('h3'), () => {
            waiting.forEach((image, position) => {
                let item = existing.get(image.filename);
                existing.delete(image.filename);
                if (!item) {
                    item = document.createElement('li');
                    item.dataset.filename = image.filename;
                }
                if (list.children[position] !== item) list.insertBefore(item, list.children[position] || null);
                paintJob(item, waitingImageHTML(image));
                const job = waitingJob(image.filename);
                const status = item.querySelector('.waiting-status');
                paintJob(status, waitingStatusHTML(image, job));
                if (job) updateJobProgress(status, job, true);
            });
            existing.forEach(item => item.remove());
        });
    });
}

async function prepareWaiting(body) {
    const res = await authFetch(`${API_BASE}/images/prepare`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
    });
    const answer = await res.json();
    if (!answer.success && answer.data?.reason !== 'in_progress') throw new Error(answer.error);
    await refreshJobs();
    return answer.data;
}

async function runWaitingAction(button) {
    if (button.getAttribute('aria-disabled') === 'true') return;
    const item = button.closest('li');
    const filename = item?.dataset.filename;
    const action = button.dataset.waitingAction;
    button.setAttribute('aria-disabled', 'true');
    try {
        if (action === 'check') {
            await loadImages();
            const image = images.find(candidate => candidate.filename === filename);
            if (image?.wanted_path) showAlert(fillJobText('waiting.still_missing', { path: image.wanted_path }), 'info');
            return;
        }
        if (action === 'all') {
            const { started, without_address: skipped } = await prepareWaiting({ all: true });
            const messages = [fillJobText('waiting.started', { n: started })];
            if (skipped.length) messages.push(fillJobText('waiting.skipped', { names: skipped.join(', ') }));
            showAlert(messages.join(' '), skipped.length ? 'info' : 'success');
            return;
        }
        await prepareWaiting({ filename, url: item.querySelector('input')?.value.trim() || '', accept_different: action === 'accept' });
    } catch (error) {
        showAlert(fillJobText('waiting.failed', { error: error.message }), 'error');
    } finally {
        button.removeAttribute('aria-disabled');
    }
}

document.addEventListener('DOMContentLoaded', () => {
    document.addEventListener('click', event => {
        const button = event.target.closest('[data-waiting-action]');
        if (button) runWaitingAction(button);
    });
    document.addEventListener('change', event => {
        if (event.target.id === 'lang-select') setTimeout(renderWaitingImages);
    });
});
