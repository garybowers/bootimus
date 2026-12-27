function imageFilename(url) {
    return url.trim().split('/').pop();
}

async function requestImageDownload(request) {
    const res = await authFetch(`${API_BASE}/images/download`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(request),
    });
    const answer = await res.json();
    const name = answer.data?.filename || imageFilename(request.url);
    let message = fillJobText('images.download_started', { name });
    let type = 'success';
    if (answer.data?.reason === 'in_progress') {
        message = fillJobText('images.download_running', { name });
        type = 'info';
    } else if (answer.data?.reason === 'exists') {
        message = fillJobText('images.name_in_library', { name });
        type = 'info';
    } else if (!answer.success) {
        throw new Error(answer.error);
    }
    notifyJobs(message, type);
    await refreshJobs();
    return answer.success || answer.data.reason === 'in_progress';
}

async function startImageDownload(request) {
    if (!request.url) {
        notifyJobs(t('images.url_required'), 'error');
        return false;
    }
    try {
        return await requestImageDownload(request);
    } catch (error) {
        notifyJobs(fillJobText('images.download_failed', { error: error.message }), 'error');
        return false;
    }
}

function imageRowURL(actions) {
    return document.getElementById(`get-iso-url-${actions.dataset.row}`).value.trim();
}

async function downloadImageRow(actions) {
    const { distro, release, catalogue, sha256, checksum } = actions.dataset;
    const request = { url: imageRowURL(actions), description: `${distro} ${release}`, catalogue_id: catalogue, catalogue_release: release };
    if (sha256) request.sha256 = sha256;
    if (checksum) request.checksum_url = checksum;
    const buttons = actions.querySelectorAll('button');
    buttons.forEach(button => { button.setAttribute('aria-disabled', 'true'); });
    await startImageDownload(request);
    buttons.forEach(button => { button.removeAttribute('aria-disabled'); });
}

function imageDownloadHTML(job, inLibrary, label) {
    const start = key => isReadOnly() ? '' : `<button type="button" class="btn btn-sm" data-image-download aria-label="${escapeHtml(`${t(key)}: ${label}`)}">${escapeHtml(t(key))}</button>`;
    if (job && jobActive(job)) {
        return `<div class="image-row-status">${jobBarHTML(job)}<span class="job-progress"></span>${job.state === 'queued' ? `<span>${escapeHtml(t('jobs.state.queued'))}</span>` : ''}</div>${isReadOnly() ? '' : jobButtonHTML('cancel', job)}`;
    }
    if (inLibrary) {
        const checked = job?.state === 'succeeded' ? t(job.details?.verification === 'verified' ? 'jobs.verified' : 'jobs.unverified') : '';
        return `<div class="image-row-status"><span class="image-row-done">✓ ${escapeHtml(t('images.in_library'))}</span>${checked ? `<span>${escapeHtml(checked)}</span>` : ''}</div>`;
    }
    if (job && job.state !== 'succeeded') {
        const reason = job.state === 'interrupted' ? t('jobs.interrupted_reason') : job.error;
        return `<div class="image-row-status"><span class="job-state-${escapeHtml(job.state)}">${escapeHtml(t(`jobs.state.${job.state}`))}</span>${reason ? `<span>${escapeHtml(reason)}</span>` : ''}</div>${start('jobs.retry')}`;
    }
    return start('images.download');
}

function renderImageDownloads() {
    const list = document.getElementById('get-images-list');
    const stored = new Set(images.map(image => image.filename));
    keepJobFocus(list, list, () => {
        list.querySelectorAll('.get-iso-actions').forEach(actions => {
            const filename = imageFilename(imageRowURL(actions));
            const job = jobFor('image_download', filename);
            paintJob(actions, imageDownloadHTML(job, stored.has(filename), `${actions.dataset.distro} ${actions.dataset.release}`));
            if (job) updateJobProgress(actions, job, true);
        });
    });
}

function showDownloadModal() {
    document.getElementById('download-form').reset();
    openModal('download-modal');
}

async function submitImageDownload(event) {
    event.preventDefault();
    const form = event.target;
    const submit = form.querySelector('[type="submit"]');
    if (submit.getAttribute('aria-disabled') === 'true') return;
    submit.setAttribute('aria-disabled', 'true');
    const started = await startImageDownload({ url: form.elements.url.value.trim(), description: form.elements.description.value });
    submit.removeAttribute('aria-disabled');
    if (started) closeModal('download-modal');
}

async function downloadNewerImage() {
    const filename = document.getElementById('image-props-filename').value;
    const image = images.find(candidate => candidate.filename === filename);
    if (!image || !image.update_url) return;
    const started = await startImageDownload({
        url: image.update_url,
        description: image.description || '',
        catalogue_id: image.catalogue_id || '',
        catalogue_release: image.catalogue_release || '',
    });
    if (started) closeModal('image-properties-modal');
}

document.addEventListener('DOMContentLoaded', () => {
    document.getElementById('download-form').addEventListener('submit', submitImageDownload);
    const list = document.getElementById('get-images-list');
    list.addEventListener('click', event => {
        const button = event.target.closest('[data-image-download]');
        if (button && button.getAttribute('aria-disabled') !== 'true') downloadImageRow(button.closest('.get-iso-actions'));
    });
    for (const type of ['input', 'change']) list.addEventListener(type, () => renderImageDownloads());
});
