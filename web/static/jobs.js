const JOBS_SEEN_KEY = 'bootimus_jobs_seen';
const JOBS_BUSY_INTERVAL = 2000;
const JOBS_IDLE_INTERVAL = 15000;
const JOBS_CHANGE_DELAY = 700;
const JOB_ICONS = {
    queued: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
    running: '<path d="M21 12a9 9 0 1 1-6.2-8.6"/>',
    succeeded: '<path d="M5 13l4 4L19 7"/>',
    failed: '<path d="M6 6l12 12M18 6L6 18"/>',
    cancelled: '<circle cx="12" cy="12" r="9"/><path d="M6 18L18 6"/>',
    interrupted: '<path d="M12 4l9 16H3z"/><path d="M12 10v4M12 17v.5"/>',
};

let jobList = [];
let jobsTimer = null;
let jobsLoaded = false;
let jobsFailed = false;
const jobsReportedHere = new Set();
const jobNotices = new Set();

function jobActive(job) {
    return job.state === 'queued' || job.state === 'running';
}

function jobKey(job) {
    return `${job.id}@${job.finished_at || ''}`;
}

function jobFor(kind, target) {
    return jobList.find(job => job.kind === kind && job.target === target && jobActive(job))
        || jobList.find(job => job.kind === kind && job.target === target);
}

function reportJobHere(kind, target, here = true) {
    if (here) jobsReportedHere.add(`${kind}:${target}`);
    else jobsReportedHere.delete(`${kind}:${target}`);
}

function mirrorShown(job) {
    return job.kind.startsWith('mirror_') && mirrorDetail?.name === job.target && !autoUpdatesPaused()
        && document.querySelector('.nav-item.active')?.dataset.tab === 'mirrors';
}

function scheduleJobs(delay) {
    clearTimeout(jobsTimer);
    jobsTimer = setTimeout(() => refreshJobs(autoUpdatesPaused()), delay);
}

function jobsMayChange() {
    if (!jobsLoaded) return;
    clearTimeout(jobsTimer);
    jobsTimer = setTimeout(refreshJobs, JOBS_CHANGE_DELAY);
}

async function refreshJobs(quietly = false) {
    clearTimeout(jobsTimer);
    if (!getToken() && document.getElementById('main-app').style.display === 'none') return;
    if (jobsLoaded && document.hidden) return;
    try {
        const res = await authFetch(`${API_BASE}/jobs`);
        const answer = await res.json();
        if (!answer.success) throw new Error(answer.error);
        jobList = answer.data || [];
        jobsFailed = false;
        await refreshPagesAfter(reportFinishedJobs());
        jobsLoaded = true;
    } catch (_) {
        jobsFailed = true;
    }
    renderJobsButton();
    if (!quietly) {
        renderJobs();
        renderImageDownloads();
        renderWaitingImages();
        renderNodeImages();
    }
    scheduleJobs(jobList.some(jobActive) ? JOBS_BUSY_INTERVAL : JOBS_IDLE_INTERVAL);
}

function readSeenJobs() {
    try {
        const seen = JSON.parse(localStorage.getItem(JOBS_SEEN_KEY));
        return seen && Array.isArray(seen.known) && Array.isArray(seen.unread) ? seen : null;
    } catch (_) {
        return null;
    }
}

function saveSeenJobs(known, unread) {
    localStorage.setItem(JOBS_SEEN_KEY, JSON.stringify({ known, unread }));
}

function reportFinishedJobs() {
    const finished = jobList.filter(job => !jobActive(job));
    const keys = finished.map(jobKey);
    const seen = readSeenJobs();
    if (!seen) {
        saveSeenJobs(keys, []);
        return [];
    }
    const fresh = finished.filter(job => !seen.known.includes(jobKey(job)));
    const troubled = fresh.filter(job => job.state === 'failed' || job.state === 'interrupted');
    const panelOpen = !document.getElementById('jobs-panel').hidden;
    const unread = panelOpen ? [] : [...seen.unread, ...troubled.map(jobKey)].filter(key => keys.includes(key));
    saveSeenJobs(keys, unread);
    const loud = fresh.filter(job => job.state !== 'cancelled' && !jobsReportedHere.has(`${job.kind}:${job.target}`) && !mirrorShown(job));
    fresh.forEach(job => reportJobHere(job.kind, job.target, false));
    if (loud.length > 3) {
        const failed = loud.filter(job => job.state !== 'succeeded').length;
        notifyJobs(t('jobs.notify.many', { succeeded: loud.length - failed, failed }), failed ? 'error' : 'success');
    } else {
        loud.forEach(job => notifyJobs(jobNotice(job), job.state === 'succeeded' ? 'success' : 'error'));
    }
    return fresh;
}

function jobNotice(job) {
    const values = { kind: jobKind(job), name: job.title, error: job.error || '' };
    return fillJobText(`jobs.notify.${job.state}`, values).trim();
}

function fillJobText(key, values) {
    return t(key).replace(/{{(\w+)}}/g, (_, name) => values[name] ?? '');
}

function notifyJobs(message, type) {
    if (!document.getElementById('jobs-panel').hidden) {
        announce(message, type === 'error');
        return;
    }
    jobNotices.add(message);
    showAlert(message, type);
}

function dismissJobNotices() {
    [...document.getElementById('notification-container').children]
        .filter(notice => jobNotices.has(notice.dataset.message))
        .forEach(notice => notice.dismiss());
    jobNotices.clear();
}

async function refreshPagesAfter(finished) {
    if (!jobsLoaded || autoUpdatesPaused()) return;
    const kinds = new Set(finished.map(job => job.kind));
    if (kinds.has('image_download') || kinds.has('boot_files') || kinds.has('imported_image') || kinds.has('netboot_files')) await loadImages();
    if (kinds.has('tool_download') && document.querySelector('.nav-item.active')?.dataset.tab === 'tools') loadTools();
    if (kinds.has('node_image_download')) await loadNodeImages();
}

function jobKind(job) {
    const key = `jobs.kind.${job.kind}`;
    const name = t(key);
    return name === key ? job.kind : name;
}

function jobStage(job) {
    const key = `jobs.stage.${job.stage}`;
    const name = job.stage ? t(key) : key;
    return name === key ? '' : name;
}

function jobTimeLeft(job) {
    if (!job.bytes_per_second || job.bytes_total <= job.bytes_done) return '';
    const minutes = Math.round((job.bytes_total - job.bytes_done) / job.bytes_per_second / 60);
    if (minutes < 1) return t('jobs.left_moment');
    if (minutes < 60) return fillJobText('jobs.left_minutes', { minutes });
    return fillJobText('jobs.left_hours', { hours: Math.floor(minutes / 60), minutes: minutes % 60 });
}

function jobProgressText(job, short) {
    if (job.state === 'queued') return jobStage(job);
    if (!job.bytes_total) return [jobStage(job), job.bytes_done ? formatBytes(job.bytes_done) : ''].filter(Boolean).join(' · ');
    const parts = [`${Math.floor(job.percent)}%`];
    if (job.bytes_done < job.bytes_total) {
        if (!short) parts.push(fillJobText('jobs.amount', { done: formatBytes(job.bytes_done), total: formatBytes(job.bytes_total) }));
        if (job.bytes_per_second) parts.push(`${formatBytes(job.bytes_per_second)}/s`);
        if (!short) parts.push(jobTimeLeft(job));
    } else {
        parts.push(jobStage(job));
    }
    return parts.filter(Boolean).join(' · ');
}

function jobBarHTML(job) {
    if (job.state !== 'running') return '';
    return `<div class="job-bar" role="progressbar" aria-label="${escapeHtml(job.title)}" aria-valuemin="0" aria-valuemax="100"><div class="job-bar-fill"></div></div>`;
}

function jobButtonHTML(action, job, label = `jobs.${action}`) {
    return `<button type="button" class="btn btn-sm" data-job-action="${action}" data-job-id="${escapeHtml(job.id)}" aria-label="${escapeHtml(`${t(label)}: ${job.title}`)}">${escapeHtml(t(label))}</button>`;
}

function updateJobProgress(element, job, short) {
    const bar = element.querySelector('.job-bar');
    if (bar) {
        const known = job.bytes_total > 0;
        bar.classList.toggle('job-bar-unknown', !known);
        bar.firstElementChild.style.width = known ? `${job.percent}%` : '';
        if (known) bar.setAttribute('aria-valuenow', String(Math.floor(job.percent)));
        else bar.removeAttribute('aria-valuenow');
    }
    const text = element.querySelector('.job-progress');
    const progress = jobProgressText(job, short);
    if (text && text.textContent !== progress) text.textContent = progress;
}

function paintJob(element, html) {
    if (element.jobMarkup === html) return;
    element.jobMarkup = html;
    element.innerHTML = html;
}

function keepJobFocus(container, fallback, change) {
    const focused = document.activeElement;
    const inside = container.contains(focused) && focused !== container;
    const { jobId, jobAction } = inside ? focused.dataset : {};
    const position = inside ? [...container.querySelectorAll('button')].indexOf(focused) : -1;
    change();
    if (!inside || (document.contains(focused) && document.activeElement === focused)) return;
    const buttons = [...container.querySelectorAll('button')];
    const next = buttons.find(button => button.dataset.jobId === jobId && button.dataset.jobAction === jobAction)
        || buttons.find(button => jobId && button.dataset.jobId === jobId)
        || buttons[Math.min(position, buttons.length - 1)]
        || fallback;
    next.focus({ preventScroll: next === fallback });
}

function jobItemHTML(job) {
    const origin = [
        jobKind(job),
        job.source && job.source !== job.title ? fillJobText('jobs.from', { source: job.source }) : '',
        job.details?.destination ? fillJobText('jobs.to', { destination: job.details.destination }) : '',
    ].filter(Boolean).join(' ');
    let outcome = '';
    if (job.state === 'failed') outcome = job.error || '';
    if (job.state === 'interrupted') outcome = t('jobs.interrupted_reason');
    if (job.state === 'succeeded' && job.kind === 'image_download') outcome = t(job.details?.verification === 'verified' ? 'jobs.verified' : 'jobs.unverified');
    const finished = job.finished_at ? new Date(job.finished_at).toLocaleString(currentLanguage(), { dateStyle: 'medium', timeStyle: 'short' }) : '';
    const actions = isReadOnly() ? '' : [
        job.can_cancel ? jobButtonHTML('cancel', job) : '',
        job.can_retry ? jobButtonHTML('retry', job) : '',
        jobActive(job) ? '' : jobButtonHTML('dismiss', job),
    ].join('');
    return `
        <div class="job-heading">
            <span class="job-name">${escapeHtml(job.title)}</span>
            <span class="job-state job-state-${escapeHtml(job.state)}"><svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${JOB_ICONS[job.state] || ''}</svg>${escapeHtml(t(`jobs.state.${job.state}`))}</span>
        </div>
        <div class="job-origin">${escapeHtml(origin)}</div>
        ${jobBarHTML(job)}
        ${jobActive(job) ? '<div class="job-progress"></div>' : ''}
        ${outcome ? `<div class="job-outcome">${escapeHtml(outcome)}</div>` : ''}
        ${finished ? `<div class="job-finished">${escapeHtml(finished)}</div>` : ''}
        ${actions ? `<div class="job-actions">${actions}</div>` : ''}`;
}

function renderJobsButton() {
    const button = document.getElementById('jobs-button');
    const active = jobList.filter(jobActive).length;
    const unread = readSeenJobs()?.unread.length || 0;
    const badge = document.getElementById('jobs-badge');
    badge.textContent = active || (unread ? '!' : '');
    badge.hidden = !active && !unread;
    badge.classList.toggle('jobs-badge-attention', unread > 0);
    const label = [
        t('jobs.title'),
        active ? fillJobText('jobs.active', { count: active }) : '',
        unread ? fillJobText('jobs.unread', { count: unread }) : '',
    ].filter(Boolean).join(', ');
    button.setAttribute('aria-label', label);
    button.title = label;
}

function renderJobs() {
    const panel = document.getElementById('jobs-panel');
    if (panel.hidden) return;
    const groups = { running: [], queued: [], recent: [] };
    jobList.forEach(job => groups[jobActive(job) ? job.state : 'recent'].push(job));
    keepJobFocus(panel, document.getElementById('jobs-heading'), () => {
        for (const [name, jobs] of Object.entries(groups)) {
            document.getElementById(`jobs-group-${name}`).hidden = jobs.length === 0;
            renderJobItems(document.getElementById(`jobs-${name}`), jobs);
        }
        document.getElementById('jobs-clear').hidden = isReadOnly() || groups.recent.length === 0;
        const message = document.getElementById('jobs-message');
        message.hidden = !jobsFailed && jobList.length > 0;
        message.textContent = t(jobsFailed ? 'jobs.unavailable' : 'jobs.empty');
    });
}

function renderJobItems(list, jobs) {
    const existing = new Map([...list.children].map(item => [item.dataset.job, item]));
    jobs.forEach((job, position) => {
        let item = existing.get(job.id);
        existing.delete(job.id);
        if (!item) {
            item = document.createElement('li');
            item.className = 'job';
            item.dataset.job = job.id;
        }
        if (list.children[position] !== item) list.insertBefore(item, list.children[position] || null);
        paintJob(item, jobItemHTML(job));
        updateJobProgress(item, job, false);
    });
    existing.forEach(item => item.remove());
}

function setJobsOpen(open, returnFocus) {
    const panel = document.getElementById('jobs-panel');
    const button = document.getElementById('jobs-button');
    if (panel.hidden !== open) return;
    panel.hidden = !open;
    button.setAttribute('aria-expanded', String(open));
    if (open) {
        dismissJobNotices();
        const seen = readSeenJobs();
        if (seen) saveSeenJobs(seen.known, []);
        renderJobsButton();
        renderJobs();
        refreshJobs();
    } else if (returnFocus) {
        button.focus();
    }
}

async function changeJob(action, id) {
    try {
        const query = id ? `?id=${encodeURIComponent(id)}` : '';
        const res = await authFetch(`${API_BASE}/jobs/${action}${query}`, { method: 'POST' });
        const answer = await res.json();
        if (!answer.success) throw new Error(answer.error);
        if (action === 'clear') showAlert(t('jobs.cleared'), 'success');
    } catch (error) {
        showAlert(fillJobText('jobs.action_failed', { error: error.message }), 'error');
    }
    await refreshJobs();
}

function uploadsRunning() {
    return [...pendingUploads.values()].some(upload => !upload.error);
}

document.addEventListener('DOMContentLoaded', () => {
    const menu = document.getElementById('jobs-menu');
    const panel = document.getElementById('jobs-panel');
    document.getElementById('jobs-button').addEventListener('click', () => setJobsOpen(panel.hidden));
    document.getElementById('jobs-close').addEventListener('click', () => setJobsOpen(false, true));
    document.getElementById('jobs-clear').addEventListener('click', () => changeJob('clear'));
    menu.addEventListener('keydown', event => {
        if (event.key !== 'Escape' || panel.hidden) return;
        event.stopPropagation();
        setJobsOpen(false, true);
    });
    menu.addEventListener('focusout', event => {
        if (event.relatedTarget && !menu.contains(event.relatedTarget)) setJobsOpen(false);
    });
    document.addEventListener('click', event => {
        const action = event.target.closest('[data-job-action]');
        if (action?.dataset.jobId) changeJob(action.dataset.jobAction, action.dataset.jobId);
        else if (!event.composedPath().includes(menu)) setJobsOpen(false);
    });
    document.addEventListener('change', event => {
        if (event.target.id === 'lang-select') setTimeout(() => { renderJobsButton(); renderJobs(); renderImageDownloads(); });
    });
    document.addEventListener('visibilitychange', () => { if (!document.hidden && jobsLoaded) refreshJobs(); });
    window.addEventListener('beforeunload', event => { if (uploadsRunning()) event.preventDefault(); });
});
