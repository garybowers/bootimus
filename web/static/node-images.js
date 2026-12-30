let nodeImages = [];
let kubernetesProviders = [];
let joiningNodes = [];
let nodeImagesLoaded = false;
let joiningNodesLoaded = false;
let nodeImageUpdating = null;
let nodeLinkRequest = null;

function nodeEl(id) {
    return document.getElementById(id);
}

function nodeText(key, params) {
    return escapeHtml(t(key, params));
}

async function nodeAPI(path, body, signal) {
    const options = body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal };
    let result;
    try {
        result = await (await authFetch(`${API_BASE}${path}`, options)).json();
    } catch (_) {
        throw new Error(t('nodes.request_failed'));
    }
    if (!result.success) throw new Error(result.error || t('nodes.request_failed'));
    return result;
}

function providerLabel(name) {
    const provider = kubernetesProviders.find(p => p.name === name);
    if (provider && provider.label) return provider.label;
    return name ? name.charAt(0).toUpperCase() + name.slice(1) : '-';
}

async function loadKubernetesProviders() {
    try {
        kubernetesProviders = (await nodeAPI('/kubernetes/providers')).data || [];
        renderNodeImages();
    } catch (_) {
        kubernetesProviders = [];
    }
}

async function loadNodeImages() {
    try {
        nodeImages = (await nodeAPI('/node-images')).data || [];
        nodeImagesLoaded = true;
        renderNodeImages();
        renderJoiningNodes();
    } catch (error) {
        paintJob(nodeEl('node-images-table'), `<p class="alert alert-error">${nodeText('nodes.images.load_failed')} ${escapeHtml(error.message)}</p>`);
    }
}

async function loadJoiningNodes() {
    try {
        joiningNodes = (await nodeAPI('/node-images/nodes')).data || [];
        joiningNodesLoaded = true;
        renderJoiningNodes();
    } catch (error) {
        paintJob(nodeEl('joining-nodes-table'), `<p class="alert alert-error">${nodeText('nodes.machines.load_failed')} ${escapeHtml(error.message)}</p>`);
    }
}

function loadNodePage() {
    loadNodeImages();
    loadJoiningNodes();
}

function nodeImageJob(image) {
    const job = jobFor('node_image_download', String(image.id));
    if (!job || jobActive(job)) return job;
    return new Date(job.finished_at) < new Date(image.created_at) ? undefined : job;
}

function nodeButton(action, id, label, classes = '') {
    return `<button type="button" class="btn btn-sm ${classes}" data-node-action="${action}" data-id="${escapeHtml(id)}" data-focus-key="${action}:${escapeHtml(id)}">${label}</button>`;
}

function nodeTable(headings, rows) {
    return `<div class="table-scroll"><table><thead><tr>${headings.map(key => `<th>${nodeText(key)}</th>`).join('')}</tr></thead><tbody>${rows.join('')}</tbody></table></div>`;
}

function nodeBadge(kind, text) {
    return `<span class="badge badge-${kind}">${text}</span>`;
}

function nodeImageState(image, job) {
    const lines = [];
    if (image.downloaded) lines.push(nodeBadge('success', nodeText('nodes.state.ready')));
    if (job && jobActive(job)) {
        const key = job.state === 'queued' ? 'jobs.state.queued' : image.downloaded ? 'nodes.state.updating' : 'nodes.state.downloading';
        lines.push(`${nodeBadge('info', nodeText(key))}<div class="node-progress">${jobBarHTML(job)}<span class="job-progress"></span></div>`);
    } else if (job && job.state !== 'succeeded') {
        const reason = job.state === 'interrupted' ? t('jobs.interrupted_reason') : job.state === 'failed' ? job.error : '';
        if (image.downloaded) lines.push(`<div class="node-sub">${nodeText('nodes.state.update_failed')}</div>`);
        else lines.push(nodeBadge(job.state === 'failed' ? 'danger' : 'warning', nodeText(`jobs.state.${job.state}`)));
        if (reason) lines.push(`<div class="node-sub node-problem">${escapeHtml(reason)}</div>`);
    } else if (!image.downloaded) {
        lines.push(nodeBadge('disabled', nodeText('nodes.state.missing')));
    }
    if (image.self_joining) lines.push(`<div class="node-sub">${nodeText('nodes.state.joins')}</div>`);
    return lines.join(' ');
}

function nodeImageActions(image, job) {
    if (isReadOnly()) return '-';
    const actions = [];
    if (job && jobActive(job)) {
        if (job.can_cancel) actions.push(jobButtonHTML('cancel', job));
    } else {
        if (image.self_joining && image.downloaded) actions.push(nodeButton('boot', image.id, nodeText('nodes.action.boot'), 'btn-primary'));
        if (!image.downloaded) actions.push(nodeButton('download', image.id, nodeText('images.download')));
        else if (!image.self_joining) actions.push(nodeButton('download', image.id, nodeText('nodes.action.download_again')));
        if (image.factory) actions.push(nodeButton('update', image.id, nodeText('nodes.action.update')));
    }
    actions.push(nodeButton('delete', image.id, nodeText('common.delete'), 'btn-danger'));
    return actions.join('');
}

function nodeImageSource(image) {
    if (image.factory) return escapeHtml(image.factory.replace(/^https?:\/\//, ''));
    if (!image.image_ref) return '-';
    const short = image.image_ref.length > 24 ? `${image.image_ref.slice(0, 24)}…` : image.image_ref;
    return `<code title="${escapeHtml(image.image_ref)}">${escapeHtml(short)}</code>`;
}

function renderNodeImages() {
    if (!nodeImagesLoaded) return;
    const container = nodeEl('node-images-table');
    container.classList.remove('loading');
    if (!nodeImages.length) {
        paintJob(container, `<p class="node-empty">${nodeText('nodes.images.empty')}</p>`);
        return;
    }
    const jobs = nodeImages.map(nodeImageJob);
    paintJob(container, nodeTable(['nodes.column.name', 'nodes.column.system', 'nodes.column.source', 'nodes.column.state', 'nodes.column.machines', 'nodes.column.actions'], nodeImages.map((image, i) => `
        <tr data-node-image="${escapeHtml(image.id)}">
            <td><strong>${escapeHtml(image.name || '-')}</strong></td>
            <td>${escapeHtml(providerLabel(image.provider))}<div class="node-sub">${escapeHtml([image.version, image.arch].filter(Boolean).join(' · '))}</div></td>
            <td class="node-source">${nodeImageSource(image)}</td>
            <td class="node-state">${nodeImageState(image, jobs[i])}</td>
            <td>${Number(image.node_count) || 0}</td>
            <td class="node-actions">${nodeImageActions(image, jobs[i])}</td>
        </tr>`)));
    container.querySelectorAll('[data-node-image]').forEach((row, i) => {
        if (jobs[i]) updateJobProgress(row, jobs[i], true);
    });
}

function joiningNodeState(node) {
    if (node.enrollment_state !== 'approved') return node.enrollment_state;
    return node.token_expires_at && new Date(node.token_expires_at) < new Date() ? 'expired' : 'approved';
}

function joiningNodeStateHTML(node) {
    const state = joiningNodeState(node);
    const kinds = { approved: 'info', expired: 'warning', installing: 'info', installed: 'success' };
    if (!kinds[state]) return escapeHtml(state || '-');
    return `${nodeBadge(kinds[state], nodeText(`nodes.machine_state.${state}`))}<div class="node-sub">${nodeText(`nodes.machine_state.${state}_help`)}</div>`;
}

function nodeName(mac) {
    return joiningNodes.find(node => node.mac_address === mac)?.name || clients.find(client => client.mac_address === mac)?.name || mac;
}

function nodeImageName(id) {
    return nodeImages.find(image => image.id === id)?.name || `#${id}`;
}

function renderJoiningNodes() {
    if (!joiningNodesLoaded) return;
    const container = nodeEl('joining-nodes-table');
    container.classList.remove('loading');
    nodeEl('joining-nodes-next').hidden = !joiningNodes.length;
    if (!joiningNodes.length) {
        paintJob(container, `<p class="node-empty">${nodeText('nodes.machines.empty')}</p>`);
        return;
    }
    paintJob(container, nodeTable(['nodes.column.machine', 'nodes.column.image', 'nodes.column.state', 'nodes.column.added', 'nodes.column.actions'], joiningNodes.map(node => {
        const mac = node.mac_address;
        const added = node.approved_at ? new Date(node.approved_at).toLocaleString(currentLanguage(), { dateStyle: 'medium', timeStyle: 'short' }) : '-';
        const actions = isReadOnly() ? '-' : [
            nodeButton('again', mac, nodeText('nodes.machines.again')),
            node.enrollment_state === 'installed' ? '' : nodeButton('mark', mac, nodeText('nodes.machines.mark')),
            nodeButton('remove', mac, nodeText('nodes.machines.remove'), 'btn-danger'),
        ].join('');
        return `<tr>
            <td>${node.name ? `<strong>${escapeHtml(node.name)}</strong><br>` : ''}<code>${escapeHtml(mac)}</code></td>
            <td>${escapeHtml(nodeImageName(node.node_image_id))}</td>
            <td class="node-state">${joiningNodeStateHTML(node)}</td>
            <td>${escapeHtml(added)}</td>
            <td class="node-actions">${actions}</td>
        </tr>`;
    })));
}

function setNodeImageSource(source) {
    if (source !== 'link') stopReadingNodeLink();
    selectSubtab(nodeEl('node-image-sources'), tab => tab.dataset.source === source);
    nodeEl('node-image-link-panel').hidden = source !== 'link';
    nodeEl('node-image-typed-panel').hidden = source !== 'typed';
}

function resetNodeImageDialog() {
    stopReadingNodeLink();
    nodeEl('node-image-link-form').reset();
    nodeEl('node-image-form').reset();
    clearFieldError(nodeEl('node-image-link'));
    nodeEl('node-image-result').innerHTML = '';
}

function openNodeImageDialog(image) {
    nodeImageUpdating = image;
    resetNodeImageDialog();
    nodeEl('node-image-title').textContent = image ? t('nodes.form.update_title', { name: image.name }) : t('nodes.images.add');
    nodeEl('node-image-sources').hidden = Boolean(image);
    nodeEl('node-image-update-help').hidden = !image;
    nodeEl('node-image-link-name-group').hidden = Boolean(image);
    nodeEl('node-image-link-submit').textContent = t(image ? 'nodes.form.submit_update' : 'nodes.form.submit_link');
    setNodeImageSource('link');
    openModal('node-image-modal');
}

async function showAddNodeImageModal() {
    openNodeImageDialog(null);
    if (!kubernetesProviders.length) await loadKubernetesProviders();
    nodeEl('node-image-provider').innerHTML = kubernetesProviders.map(p => `<option value="${escapeHtml(p.name)}">${escapeHtml(p.label)}</option>`).join('');
    showNodeImageProvider();
}

function showNodeImageProvider() {
    const provider = kubernetesProviders.find(p => p.name === nodeEl('node-image-provider').value);
    nodeEl('node-image-provider-fields').hidden = !provider;
    if (!provider) return;
    nodeEl('node-image-version-label').textContent = provider.version_label || t('nodes.form.version');
    nodeEl('node-image-version').placeholder = provider.version_default || '';
    nodeEl('node-image-ref-label').textContent = provider.ref_label || t('nodes.form.reference');
    nodeEl('node-image-ref').placeholder = provider.ref_default || '';
    nodeEl('node-image-ref-help').textContent = provider.ref_help || '';
}

function showNodeImageError(message) {
    nodeEl('node-image-result').innerHTML = `<div class="alert alert-error" role="alert">${escapeHtml(message)}</div>`;
}

async function whileSending(form, work) {
    const button = form.querySelector('[type="submit"]');
    if (button.getAttribute('aria-disabled') === 'true') return;
    button.setAttribute('aria-disabled', 'true');
    try {
        await work();
    } finally {
        button.removeAttribute('aria-disabled');
    }
}

function showReadingNodeLink(key) {
    nodeEl('node-image-reading-text').textContent = t(key);
    announce(t(key));
}

function startReadingNodeLink() {
    const form = nodeEl('node-image-link-form');
    const request = new AbortController();
    const slow = setTimeout(() => showReadingNodeLink('nodes.form.reading_slow'), 5000);
    form.setAttribute('aria-busy', 'true');
    form.querySelectorAll('input').forEach(field => { field.readOnly = true; });
    nodeEl('node-image-link-submit').setAttribute('aria-disabled', 'true');
    nodeEl('node-image-reading').hidden = false;
    showReadingNodeLink('nodes.form.reading');
    nodeLinkRequest = { request, slow };
    return request.signal;
}

function stopReadingNodeLink() {
    if (!nodeLinkRequest) return;
    const { request, slow } = nodeLinkRequest;
    nodeLinkRequest = null;
    clearTimeout(slow);
    request.abort();
    const form = nodeEl('node-image-link-form');
    form.removeAttribute('aria-busy');
    form.querySelectorAll('input').forEach(field => { field.readOnly = false; });
    nodeEl('node-image-link-submit').removeAttribute('aria-disabled');
    nodeEl('node-image-reading').hidden = true;
}

async function submitNodeImageLink(event) {
    event.preventDefault();
    if (nodeLinkRequest) return;
    const input = nodeEl('node-image-link');
    const body = { url: input.value.trim() };
    if (nodeImageUpdating) body.id = nodeImageUpdating.id;
    else body.name = nodeEl('node-image-link-name').value.trim();
    clearFieldError(input);
    const signal = startReadingNodeLink();
    let image;
    try {
        image = (await nodeAPI('/node-images/import', body, signal)).data.image;
    } catch (error) {
        if (signal.aborted) {
            loadNodeImages();
            return;
        }
        stopReadingNodeLink();
        showFieldError(input, error.message);
        return;
    }
    if (!signal.aborted) closeModal('node-image-modal');
    showAlert(t('images.download_started', { name: image.name }), 'success');
    if (!image.self_joining) showAlert(t('nodes.no_token'), 'info');
    await refreshJobs();
    await loadNodeImages();
}

function submitTypedNodeImage(event) {
    event.preventDefault();
    return whileSending(event.target, async () => {
        nodeEl('node-image-result').innerHTML = '';
        try {
            const image = (await nodeAPI('/node-images', {
                name: nodeEl('node-image-name').value.trim(),
                provider: nodeEl('node-image-provider').value,
                version: nodeEl('node-image-version').value.trim(),
                image_ref: nodeEl('node-image-ref').value.trim(),
            })).data;
            closeModal('node-image-modal');
            showAlert(t('nodes.typed_added', { name: image.name }), 'success');
            await loadNodeImages();
        } catch (error) {
            showNodeImageError(error.message);
        }
    });
}

async function runNodeAction(work, message) {
    try {
        await work();
        showAlert(message, 'success');
    } catch (error) {
        showAlert(error.message, 'error');
    }
}

async function downloadNodeImage(id) {
    const image = nodeImages.find(item => item.id === id);
    await runNodeAction(() => nodeAPI(`/node-images/download?id=${id}`, {}), t('images.download_started', { name: image.name }));
    await refreshJobs();
}

async function deleteNodeImage(id) {
    const image = nodeImages.find(item => item.id === id);
    if (!confirm(t('nodes.delete_confirm', { name: image.name }))) return;
    await runNodeAction(() => nodeAPI(`/node-images/delete?id=${id}`, {}), t('nodes.deleted', { name: image.name }));
    loadNodePage();
}

async function changeJoiningNode(path, mac, message) {
    await runNodeAction(() => nodeAPI(`/clusters/nodes/${path}`, { mac }), message);
    loadNodePage();
    loadClients();
}

const nodeActions = {
    boot: id => showNodeMachinesModal(Number(id)),
    download: id => downloadNodeImage(Number(id)),
    update: id => openNodeImageDialog(nodeImages.find(image => image.id === Number(id))),
    delete: id => deleteNodeImage(Number(id)),
    again: mac => {
        if (confirm(t('nodes.machines.confirm_again', { name: nodeName(mac) }))) changeJoiningNode('reinstall', mac, t('nodes.machines.done_again', { name: nodeName(mac) }));
    },
    mark: mac => changeJoiningNode('mark-installed', mac, t('nodes.machines.done_mark', { name: nodeName(mac) })),
    remove: mac => {
        if (confirm(t('nodes.machines.confirm_remove', { name: nodeName(mac) }))) changeJoiningNode('unassign', mac, t('nodes.machines.done_remove', { name: nodeName(mac) }));
    },
};

function machineRefusal(client) {
    if (client.cluster_id) return t('nodes.pick.in_cluster');
    if (!client.enabled) return t('nodes.pick.disabled');
    return '';
}

function machineNote(client) {
    if (['waiting', 'installing'].includes(client.install_state)) return t('nodes.pick.unfinished_install');
    return client.node_image_id ? t('nodes.pick.uses', { name: nodeImageName(client.node_image_id) }) : '';
}

function renderNodeMachineChoices() {
    const choices = nodeEl('node-machines-known');
    nodeEl('node-machines-search').hidden = !clients.length;
    choices.hidden = !clients.length;
    nodeEl('node-machines-none').hidden = clients.length > 0;
    choices.innerHTML = clients.map((client, i) => {
        const refusal = machineRefusal(client);
        const note = refusal || machineNote(client);
        return `<div class="node-pick" data-search="${escapeHtml(`${client.name || ''} ${client.mac_address}`.toLowerCase())}">
            <input type="checkbox" id="node-pick-${i}" value="${escapeHtml(client.mac_address)}" ${refusal ? 'disabled' : ''}>
            <label for="node-pick-${i}">${client.name ? `<strong>${escapeHtml(client.name)}</strong> ` : ''}<code>${escapeHtml(client.mac_address)}</code>${note ? ` <span class="node-sub">${escapeHtml(note)}</span>` : ''}</label>
        </div>`;
    }).join('');
}

function pickedMachines() {
    return [...nodeEl('node-machines-known').querySelectorAll('input:checked')].map(box => box.value);
}

function countPickedMachines() {
    nodeEl('node-machines-count').textContent = t('nodes.pick.selected', { count: pickedMachines().length });
}

function filterNodeMachines() {
    const words = nodeEl('node-machines-filter').value.toLowerCase().split(/\s+/).filter(Boolean);
    nodeEl('node-machines-known').querySelectorAll('.node-pick').forEach(row => {
        row.hidden = !words.every(word => row.dataset.search.includes(word));
    });
}

async function showNodeMachinesModal(imageID) {
    await loadClients();
    const ready = nodeImages.filter(image => image.self_joining && image.downloaded);
    nodeEl('node-machines-form').reset();
    clearFieldError(nodeEl('node-machines-macs'));
    nodeEl('node-machines-image').innerHTML = ready.map(image => `<option value="${escapeHtml(image.id)}" ${image.id === imageID ? 'selected' : ''}>${escapeHtml(image.name)}</option>`).join('');
    nodeEl('node-machines-unready').hidden = ready.length > 0;
    nodeEl('node-machines-fields').hidden = !ready.length;
    renderNodeMachineChoices();
    countPickedMachines();
    showNodeMachinesForm();
    openModal('node-machines-modal');
}

function showNodeMachinesForm() {
    nodeEl('node-machines-form').hidden = false;
    nodeEl('node-machines-result').hidden = true;
}

function typedMachines() {
    return nodeEl('node-machines-macs').value.split(/[\s,;]+/).filter(Boolean).map(mac => mac.toLowerCase().replaceAll('-', ':'));
}

function submitNodeMachines(event) {
    event.preventDefault();
    const field = nodeEl('node-machines-macs');
    const typed = typedMachines();
    const wrong = typed.find(mac => !/^([0-9a-f]{2}:){5}[0-9a-f]{2}$/.test(mac));
    if (wrong) {
        showFieldError(field, t('nodes.pick.mac_invalid', { mac: wrong }));
        return undefined;
    }
    const macs = [...new Set([...pickedMachines(), ...typed])];
    if (!macs.length) {
        showFieldError(field, t('nodes.pick.none_chosen'));
        return undefined;
    }
    return whileSending(event.target, async () => {
        let results;
        try {
            results = (await nodeAPI('/node-images/nodes/assign', {
                node_image_id: Number(nodeEl('node-machines-image').value), macs, reboot: nodeEl('node-machines-wake').checked,
            })).data.results;
        } catch (error) {
            showFieldError(field, error.message);
            return;
        }
        showNodeMachineResults(results);
        loadNodePage();
        loadClients();
    });
}

function showNodeMachineResults(results) {
    const refused = results.filter(result => !result.ok);
    const ready = results.length - refused.length;
    const unwoken = results.filter(result => result.ok && result.error).length;
    const heading = [
        ready ? t('nodes.result.ready_count', { count: ready }) : '',
        unwoken ? t('nodes.result.not_woken_count', { count: unwoken }) : '',
        refused.length ? t('nodes.result.refused_count', { count: refused.length }) : '',
    ].filter(Boolean).join(' · ');
    nodeEl('node-machines-result-title').textContent = heading;
    nodeEl('node-machines-results').innerHTML = results.map(result => `
        <li>
            <div><strong>${escapeHtml(nodeName(result.mac))}</strong>${nodeName(result.mac) === result.mac ? '' : ` <code>${escapeHtml(result.mac)}</code>`}</div>
            ${nodeBadge(result.ok ? 'success' : 'danger', nodeText(result.ok ? 'nodes.result.ready' : 'nodes.result.refused'))}
            ${result.ok && result.error ? `<div class="node-sub node-caution">${nodeText('nodes.result.not_woken')}</div>` : ''}
            ${result.error ? `<div class="node-sub ${result.ok ? '' : 'node-problem'}">${escapeHtml(result.error)}</div>` : ''}
        </li>`).join('');
    nodeEl('node-machines-next').hidden = !ready;
    nodeEl('node-machines-back').hidden = !refused.length;
    nodeEl('node-machines-form').hidden = true;
    nodeEl('node-machines-result').hidden = false;
    const image = nodeEl('node-machines-image').value;
    nodeEl('node-machines-form').reset();
    nodeEl('node-machines-image').value = image;
    nodeEl('node-machines-macs').value = refused.map(result => result.mac).join('\n');
    filterNodeMachines();
    countPickedMachines();
    focusElement(nodeEl('node-machines-result-title'));
}

document.addEventListener('DOMContentLoaded', () => {
    const tab = nodeEl('clusters-tab');
    tab.addEventListener('click', event => {
        const button = event.target.closest('[data-node-action]');
        if (button) nodeActions[button.dataset.nodeAction](button.dataset.id);
    });
    nodeEl('node-image-sources').addEventListener('click', event => {
        const source = event.target.closest('[data-source]')?.dataset.source;
        if (source) setNodeImageSource(source);
    });
    nodeEl('node-image-link-form').addEventListener('submit', submitNodeImageLink);
    nodeEl('node-image-form').addEventListener('submit', submitTypedNodeImage);
    nodeEl('node-image-provider').addEventListener('change', showNodeImageProvider);
    nodeEl('node-machines-form').addEventListener('submit', submitNodeMachines);
    nodeEl('node-machines-known').addEventListener('change', countPickedMachines);
    nodeEl('node-machines-filter').addEventListener('input', filterNodeMachines);
    nodeEl('node-machines-back').addEventListener('click', () => {
        showNodeMachinesForm();
        nodeEl('node-machines-macs').focus();
    });
    nodeEl('lang-select').addEventListener('change', () => setTimeout(() => {
        renderNodeImages();
        renderJoiningNodes();
    }));
});
