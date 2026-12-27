const BOOT_MENU_ICONS = {
    up: '<polyline points="18 15 12 9 6 15"/>',
    down: '<polyline points="6 9 12 15 18 9"/>',
    move: '<path d="M15 3h6v18h-6"/><polyline points="9 8 13 12 9 16"/><line x1="3" y1="12" x2="13" y2="12"/>',
    edit: '<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/>',
    remove: '<line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/>',
    toggle: '<polyline points="9 18 15 12 9 6"/>',
    grip: '<circle cx="9" cy="6" r="1"/><circle cx="15" cy="6" r="1"/><circle cx="9" cy="12" r="1"/><circle cx="15" cy="12" r="1"/><circle cx="9" cy="18" r="1"/><circle cx="15" cy="18" r="1"/>',
};
const BOOT_MENU_OPTIONS = ['local', 'shell', 'reboot'];
const BOOT_MENU_BUILT_IN = ['tools', 'san', 'lock', 'back', ...BOOT_MENU_OPTIONS];

class BootMenuLayout {
    constructor(root, { changed }) {
        this.root = root;
        this.list = root.querySelector('.menu-layout');
        this.status = root.querySelector('.menu-layout-status');
        this.dialog = document.getElementById('submenu-dialog');
        this.changed = changed;
        this.menus = new Map();
        this.tools = [];
        this.revision = '';
        this.open = new Set();
        this.form = null;
        this.pending = 0;
        this.queue = Promise.resolve();
        root.querySelector('[data-layout-new]').addEventListener('click', () => this.editSubmenu(0));
        root.querySelector('[data-layout-reset]').addEventListener('click', () => this.reset());
        this.dialog.querySelector('form').addEventListener('submit', event => {
            event.preventDefault();
            this.saveSubmenu();
        });
        this.dialog.querySelector('[data-submenu-cancel]').addEventListener('click', () => this.dialog.close());
        this.dialog.querySelector('[data-submenu-delete]').addEventListener('click', () => this.deleteSubmenu());
    }

    text(key, params = {}) {
        const safe = Object.fromEntries(Object.entries(params).map(([name, value]) => [name, String(value).replaceAll('$', '$$$$')]));
        return t(`bootmenu.${key}`, safe);
    }

    async request(path, method = 'GET', body = undefined) {
        const response = await authFetch(`${API_BASE}${path}`, { method, headers: { 'Content-Type': 'application/json' }, body: body && JSON.stringify(body) });
        const result = await response.json();
        if (!result.success) throw Object.assign(new Error(result.error || response.statusText), { status: response.status });
        return result.data;
    }

    async load() {
        try {
            this.adopt(await this.request('/boot-menu/layout'));
        } catch (error) {
            this.fail(error);
        }
    }

    adopt(view) {
        this.revision = view.revision;
        this.tools = view.tools;
        this.menus = new Map(view.menus.map(menu => [menu.id, menu]));
        this.root.querySelector('[data-layout-new]').hidden = isReadOnly();
        this.root.querySelector('[data-layout-reset]').hidden = isReadOnly() || !view.menus.some(menu => menu.arranged);
        this.render();
    }

    fail(error) {
        const message = error.status === 409 ? error.message : `${this.text('layout_failed')} ${error.message}`;
        this.announce(message);
        showAlert(message, 'error');
    }

    announce(message) {
        this.status.textContent = '';
        requestAnimationFrame(() => { this.status.textContent = message; });
    }

    menuName(id) {
        return id ? this.menus.get(id).name : this.text('main_menu');
    }

    label(entry) {
        if (BOOT_MENU_BUILT_IN.includes(entry.kind)) return this.text(`entry_${entry.kind}`);
        if (entry.kind === 'heading' && !entry.label.trim()) return this.text('entry_blank');
        return entry.label;
    }

    submenuID(entry) {
        return entry.kind === 'group' ? Number(entry.key.slice(6)) : null;
    }

    contains(outer, inner) {
        for (let id = inner; id; id = this.menus.get(id).parent_id) {
            if (id === outer) return true;
        }
        return false;
    }

    allowed(entry, menu) {
        if (entry.kind === 'lock') return menu === 0;
        if (entry.kind === 'back') return false;
        if (BOOT_MENU_OPTIONS.includes(entry.kind)) return !this.menus.get(menu).entries.some(other => other.kind === entry.kind);
        const submenu = this.submenuID(entry);
        return submenu === null || !this.contains(submenu, menu);
    }

    destinations(entry, from) {
        const found = [];
        const walk = (id, depth) => {
            if (id !== from && this.allowed(entry, id)) found.push({ id, label: '\u00a0'.repeat(depth * 3) + this.menuName(id) });
            for (const child of this.menus.values()) {
                if (child.id && child.parent_id === id) walk(child.id, depth + 1);
            }
        };
        walk(0, 0);
        return found;
    }

    save(ids) {
        const menus = [...new Set(ids)].map(id => ({ id, entries: this.menus.get(id).entries.map(entry => entry.key) }));
        this.pending++;
        this.queue = this.queue.then(async () => {
            let view = null;
            try {
                view = await this.request('/boot-menu/layout', 'PUT', { revision: this.revision, menus });
                this.revision = view.revision;
            } catch (error) {
                this.fail(error);
                view = await this.request('/boot-menu/layout').catch(() => null);
                if (view) this.revision = view.revision;
            }
            this.pending--;
            if (this.pending || !view) return;
            this.adopt(view);
            this.changed();
        });
    }

    move(entry, from, to, index) {
        const source = this.menus.get(from).entries;
        const position = source.indexOf(entry);
        if (from === to && index > position) index--;
        if (from === to && index === position) return;
        source.splice(position, 1);
        const target = this.menus.get(to).entries;
        target.splice(index, 0, entry);
        const submenu = this.submenuID(entry);
        if (submenu !== null) this.menus.get(submenu).parent_id = to;
        for (let id = to; id; id = this.menus.get(id).parent_id) this.open.add(id);
        this.form = null;
        const name = this.label(entry);
        if (from === to) this.announce(this.text('moved', { name, position: index + 1, total: target.length }));
        else this.announce(this.text('moved_to', { name, menu: this.menuName(to), position: index + 1, total: target.length }));
        this.render();
        this.save([from, to]);
    }

    step(entry, menu, offset) {
        const entries = this.menus.get(menu).entries;
        const position = entries.indexOf(entry);
        const next = position + offset;
        if (next < 0 || next >= entries.length) {
            this.announce(this.text(offset < 0 ? 'already_first' : 'already_last', { name: this.label(entry) }));
            return;
        }
        this.move(entry, menu, menu, offset < 0 ? next : next + 1);
        this.focus(entry.key, menu, next, offset < 0 ? 'up' : 'down');
    }

    remove(entry, menu) {
        const entries = this.menus.get(menu).entries;
        const position = entries.indexOf(entry);
        entries.splice(position, 1);
        this.announce(this.text('removed', { name: this.label(entry), menu: this.menuName(menu) }));
        this.render();
        const next = Math.min(position, entries.length - 1);
        if (next >= 0) this.focus(entries[next].key, menu, next, 'down');
        else this.row(menu, null)?.querySelector('[data-action="add"]')?.focus();
        this.save([menu]);
    }

    canRemove(entry, menu) {
        if (entry.kind === 'heading' || entry.kind === 'tool') return true;
        if (entry.kind === 'local') return menu !== 0;
        if (entry.kind === 'tools' || entry.kind === 'san') return false;
        return BOOT_MENU_OPTIONS.includes(entry.kind);
    }

    focus(key, menu, index, action) {
        const row = [...this.list.querySelectorAll('.menu-entry')].find(row => row.dataset.key === key && row.dataset.menu === String(menu) && row.dataset.index === String(index));
        const target = row?.querySelector(`:scope > .menu-entry-row [data-action="${action}"]`) || row?.querySelector('button');
        target?.focus();
        target?.scrollIntoView({ block: 'nearest' });
    }

    row(menu, index) {
        return this.list.querySelector(index === null ? `[data-add-menu="${menu}"]` : `.menu-entry[data-menu="${menu}"][data-index="${index}"]`);
    }

    remembered() {
        const active = document.activeElement;
        if (!this.list.contains(active)) return null;
        const holder = active.closest('.menu-entry-row, [data-add-menu]');
        if (!holder) return null;
        const entry = holder.closest('.menu-entry');
        const action = active.dataset.action;
        if (holder.dataset.addMenu) return () => this.row(holder.dataset.addMenu, null)?.querySelector(`[data-action="${action}"]`)?.focus({ preventScroll: true });
        const { key, menu } = entry.dataset;
        return () => {
            const rows = [...this.list.querySelectorAll('.menu-entry')].filter(row => row.dataset.key === key && row.dataset.menu === menu);
            const row = rows.find(row => row.dataset.index === entry.dataset.index) || rows[0];
            row?.querySelector(`:scope > .menu-entry-row [data-action="${action}"]`)?.focus({ preventScroll: true });
        };
    }

    element(name, attributes = {}, ...children) {
        const element = document.createElement(name);
        for (const [key, value] of Object.entries(attributes)) {
            if (value === false || value === null || value === undefined) continue;
            if (key.startsWith('on')) element.addEventListener(key.slice(2), value);
            else element.setAttribute(key, value === true ? '' : value);
        }
        element.append(...children.filter(child => child !== null));
        return element;
    }

    icon(name) {
        const holder = this.element('span', { 'aria-hidden': 'true', class: `menu-icon menu-icon-${name}` });
        holder.innerHTML = `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${BOOT_MENU_ICONS[name]}</svg>`;
        return holder;
    }

    action(name, icon, label, run, attributes = {}) {
        return this.element('button', { type: 'button', class: 'btn btn-icon btn-sm read-ok', 'data-action': name, 'aria-label': label, title: label, onclick: run, ...attributes }, this.icon(icon));
    }

    render() {
        const restore = this.remembered();
        const draft = this.form && this.list.querySelector('.menu-entry-form');
        const values = draft && [...draft.elements].map(field => field.value);
        this.list.replaceChildren(this.renderMenu(0));
        if (values) [...this.list.querySelector('.menu-entry-form')?.elements || []].forEach((field, index) => {
            if (field.tagName !== 'BUTTON') field.value = values[index];
        });
        restore?.();
    }

    renderMenu(id) {
        const menu = this.menus.get(id);
        const list = this.element('ul', { class: 'menu-entries', role: 'list', 'aria-label': this.text('entries_of', { name: this.menuName(id) }) });
        menu.entries.forEach((entry, index) => list.append(this.renderEntry(entry, id, index, menu.entries.length)));
        const holder = this.element('div', { class: 'menu-group', id: `boot-menu-entries-${id}` }, list);
        if (!isReadOnly()) holder.append(this.renderAdd(id));
        return holder;
    }

    renderEntry(entry, menu, index, total) {
        const name = this.label(entry);
        const submenu = this.submenuID(entry);
        const expanded = submenu !== null && this.open.has(submenu);
        const row = this.element('div', { class: 'menu-entry-row' });
        const item = this.element('li', { class: `menu-entry menu-entry-${entry.kind}`, 'data-key': entry.key, 'data-menu': menu, 'data-index': index }, row);
        if (!isReadOnly()) {
            const grip = this.element('span', { class: 'menu-grip', draggable: 'true', title: this.text('drag', { name }) }, this.icon('grip'));
            grip.addEventListener('dragstart', event => this.dragStart(event, entry, menu, item));
            grip.addEventListener('dragend', () => this.dragEnd());
            row.append(grip);
        }
        if (submenu !== null) {
            row.append(this.action('toggle', 'toggle', this.text('entries_of', { name }), () => {
                this.open[expanded ? 'delete' : 'add'](submenu);
                this.render();
            }, { 'aria-expanded': String(expanded), 'aria-controls': expanded ? `boot-menu-entries-${submenu}` : null }));
        }
        const kind = BOOT_MENU_BUILT_IN.includes(entry.kind) ? 'builtin' : entry.kind;
        const details = [this.text(`kind_${kind}`)];
        if (entry.kind === 'san' || entry.kind === 'lock') details.push(this.text(`note_${entry.kind}`));
        const label = this.element('span', { class: 'menu-entry-label' }, this.element('span', { class: 'menu-entry-name' }, name), this.element('span', { class: 'menu-entry-kind' }, details.join(' · ')));
        if (entry.state) label.append(this.element('span', { class: 'menu-entry-state' }, this.text(`state_${entry.state}`)));
        row.append(label);
        if (!isReadOnly()) row.append(this.renderActions(entry, menu, index, total, name, submenu));
        if (this.form && this.form.entry === entry) item.append(this.renderForm());
        if (expanded) item.append(this.renderMenu(submenu));
        this.acceptDrops(row, entry, menu, submenu);
        return item;
    }

    renderActions(entry, menu, index, total, name, submenu) {
        const actions = this.element('span', { class: 'menu-entry-actions' });
        actions.append(
            this.action('up', 'up', this.text('move_up', { name }), () => this.step(entry, menu, -1), { 'aria-disabled': index === 0 ? 'true' : null }),
            this.action('down', 'down', this.text('move_down', { name }), () => this.step(entry, menu, 1), { 'aria-disabled': index === total - 1 ? 'true' : null }),
        );
        if (this.destinations(entry, menu).length) actions.append(this.action('move', 'move', this.text('move_to', { name }), () => this.openForm({ kind: 'move', entry, menu }), this.expandedState('move', entry)));
        if (submenu !== null) actions.append(this.action('edit', 'edit', this.text('edit', { name }), () => this.editSubmenu(submenu)));
        if (entry.kind === 'heading') actions.append(this.action('edit', 'edit', this.text('edit', { name }), () => this.openForm({ kind: 'heading', entry, menu }), this.expandedState('heading', entry)));
        if (this.canRemove(entry, menu)) actions.append(this.action('remove', 'remove', this.text('remove', { name }), () => this.remove(entry, menu)));
        return actions;
    }

    expandedState(kind, entry) {
        return { 'aria-expanded': String(!!this.form && this.form.kind === kind && this.form.entry === entry) };
    }

    renderAdd(menu) {
        const label = this.text('add_entry_to', { menu: this.menuName(menu) });
        const adding = !!this.form && this.form.kind === 'add' && this.form.menu === menu;
        const holder = this.element('div', { class: 'menu-add', 'data-add-menu': menu });
        holder.append(this.element('button', { type: 'button', class: 'btn btn-sm', 'data-action': 'add', 'aria-label': label, 'aria-expanded': String(adding), onclick: () => this.openForm({ kind: 'add', menu }) }, this.text('add_entry')));
        if (adding) holder.append(this.renderForm());
        return holder;
    }

    openForm(form) {
        const same = this.form && this.form.kind === form.kind && this.form.entry === form.entry && this.form.menu === form.menu;
        this.form = null;
        this.render();
        if (same) return;
        this.form = form;
        this.render();
        this.list.querySelector('.menu-entry-form select, .menu-entry-form input').focus();
    }

    closeForm() {
        const { kind, entry, menu } = this.form;
        this.form = null;
        this.render();
        if (kind === 'add') this.row(menu, null).querySelector('[data-action="add"]').focus();
        else this.focus(entry.key, menu, this.menus.get(menu).entries.indexOf(entry), kind === 'move' ? 'move' : 'edit');
    }

    renderForm() {
        const { kind, entry, menu } = this.form;
        const form = this.element('form', { class: 'menu-entry-form', novalidate: true });
        const field = (label, control) => {
            control.id = `boot-menu-entry-${control.name}`;
            return this.element('div', { class: 'menu-form-field' }, this.element('label', { for: control.id }, label), control);
        };
        let submit;
        if (kind === 'move') {
            const select = this.element('select', { name: 'menu' }, ...this.destinations(entry, menu).map(({ id, label }) => this.element('option', { value: id }, label)));
            form.append(field(this.text('move_target'), select));
            submit = () => {
                const target = Number(select.value);
                const entries = this.menus.get(target).entries;
                const index = this.landing(entries, entry);
                this.move(entry, menu, target, index);
                this.focus(entry.key, target, index, 'move');
            };
        } else {
            const text = this.element('input', { type: 'text', maxlength: 60, name: 'heading', value: entry ? entry.label : null });
            const heading = field(this.text('heading_text'), text);
            if (kind === 'heading') {
                form.append(heading);
                submit = () => {
                    entry.label = text.value.trim();
                    entry.key = `heading:${entry.label}`;
                    this.closeForm();
                    this.announce(this.text('heading_saved', { name: this.label(entry) }));
                    this.save([menu]);
                };
            } else {
                const select = this.element('select', { name: 'entry' }, ...this.choices(menu));
                const update = () => { heading.hidden = select.value !== 'heading:'; };
                select.addEventListener('change', update);
                update();
                form.append(field(this.text('entry'), select), heading);
                submit = () => this.add(menu, select.value === 'heading:' ? `heading:${text.value.trim()}` : select.value);
            }
        }
        form.append(this.element('span', { class: 'menu-form-actions' },
            this.element('button', { type: 'submit', class: 'btn btn-sm btn-primary' }, this.text(kind === 'move' ? 'move' : kind === 'add' ? 'add' : 'apply')),
            this.element('button', { type: 'button', class: 'btn btn-sm', onclick: () => this.closeForm() }, t('common.cancel'))));
        form.addEventListener('submit', event => {
            event.preventDefault();
            submit();
        });
        form.addEventListener('keydown', event => {
            if (event.key !== 'Escape') return;
            event.stopPropagation();
            this.closeForm();
        });
        return form;
    }

    landing(entries, entry) {
        const same = entries.findLastIndex(other => other.kind === entry.kind);
        if (same >= 0) return same + 1;
        let index = entries.findIndex(other => BOOT_MENU_OPTIONS.includes(other.kind) || other.kind === 'lock' || other.kind === 'back');
        if (index < 0) return entries.length;
        while (index > 0 && entries[index - 1].kind === 'heading') index--;
        return index;
    }

    locate(key) {
        for (const menu of this.menus.values()) {
            const entry = menu.entries.find(entry => entry.key === key);
            if (entry) return { entry, menu: menu.id };
        }
        return null;
    }

    choices(menu) {
        const here = new Set(this.menus.get(menu).entries.map(entry => entry.key));
        const option = (value, label) => this.element('option', { value }, label);
        const section = (label, options) => options.length ? [this.element('optgroup', { label }, ...options)] : [];
        const options = BOOT_MENU_OPTIONS.filter(key => !here.has(key)).map(key => option(key, this.text(`entry_${key}`)));
        if (!here.has('tools') && this.locate('tools')) options.push(option('tools', this.text('entry_tools')));
        const images = [...this.menus.values()].filter(other => other.id !== menu).flatMap(other => other.entries.filter(entry => entry.kind === 'image').map(entry => option(entry.key, `${entry.label} (${this.menuName(other.id)})`)));
        return [
            option('heading:', this.text('kind_heading')),
            ...section(this.text('kind_builtin'), options),
            ...section(this.text('kind_tool'), this.tools.filter(tool => !here.has(tool.key)).map(tool => option(tool.key, tool.label))),
            ...section(this.text('other_images'), images),
        ];
    }

    add(menu, key) {
        const kind = key.split(':')[0];
        const entries = this.menus.get(menu).entries;
        const found = kind === 'heading' || BOOT_MENU_OPTIONS.includes(kind) ? null : this.locate(key);
        const entry = found ? found.entry : { ...(this.tools.find(tool => tool.key === key) || { key, kind, label: key.slice(kind.length + 1) }) };
        const index = kind === 'heading' ? 0 : this.landing(entries, entry);
        this.form = null;
        if (found) {
            this.move(entry, found.menu, menu, index);
        } else {
            entries.splice(index, 0, entry);
            this.announce(this.text('added', { name: this.label(entry), menu: this.menuName(menu) }));
            this.render();
            this.save([menu]);
        }
        this.focus(entry.key, menu, index, 'up');
    }

    dragStart(event, entry, menu, item) {
        this.dragged = { entry, menu };
        event.dataTransfer.effectAllowed = 'move';
        event.dataTransfer.setData('text/plain', this.label(entry));
        event.dataTransfer.setDragImage(item.querySelector('.menu-entry-row'), 10, 10);
        item.classList.add('dragging');
    }

    dragEnd() {
        this.dragged = null;
        for (const row of this.list.querySelectorAll('.dragging, .drop-before, .drop-after, .drop-inside')) row.classList.remove('dragging', 'drop-before', 'drop-after', 'drop-inside');
    }

    dropPlace(event, row, menu, submenu) {
        const { entry, menu: from } = this.dragged;
        const box = row.getBoundingClientRect();
        const part = (event.clientY - box.top) / box.height;
        const inside = submenu !== null && this.submenuID(entry) !== submenu && part > 0.3 && part < 0.7;
        const target = inside ? submenu : menu;
        if (target !== from && !this.allowed(entry, target)) return null;
        return { target, place: inside ? 'inside' : part < 0.5 ? 'before' : 'after' };
    }

    acceptDrops(row, entry, menu, submenu) {
        const clear = () => row.classList.remove('drop-before', 'drop-after', 'drop-inside');
        row.addEventListener('dragover', event => {
            const drop = this.dragged && this.dropPlace(event, row, menu, submenu);
            clear();
            if (!drop) return;
            event.preventDefault();
            row.classList.add(`drop-${drop.place}`);
        });
        row.addEventListener('dragleave', clear);
        row.addEventListener('drop', event => {
            const drop = this.dragged && this.dropPlace(event, row, menu, submenu);
            if (!drop) return;
            event.preventDefault();
            const { entry: moved, menu: from } = this.dragged;
            this.dragEnd();
            const entries = this.menus.get(drop.target).entries;
            const index = drop.place === 'inside' ? this.landing(entries, moved) : entries.indexOf(entry) + (drop.place === 'after' ? 1 : 0);
            this.move(moved, from, drop.target, index);
        });
    }

    editSubmenu(id) {
        const form = this.dialog.querySelector('form');
        const menu = this.menus.get(id);
        this.editing = id;
        this.showSubmenuError('');
        this.dialog.querySelector('h2').textContent = this.text(id ? 'edit_submenu' : 'new_submenu');
        form.elements.name.value = id ? menu.name : '';
        form.elements.description.value = id ? menu.description : '';
        form.elements.enabled.checked = id ? menu.enabled : true;
        const probe = { kind: 'group', key: `group:${id}` };
        form.elements.parent.replaceChildren(...this.destinations(id ? probe : { kind: 'image' }, -1).map(({ id: parent, label }) => this.element('option', { value: parent }, label)));
        form.elements.parent.value = id ? menu.parent_id : 0;
        this.dialog.querySelector('[data-submenu-delete]').hidden = !id;
        this.dialog.showModal();
        form.elements.name.focus();
    }

    showSubmenuError(message) {
        const error = this.dialog.querySelector('#submenu-error');
        const name = this.dialog.querySelector('form').elements.name;
        error.textContent = message;
        error.hidden = !message;
        name.toggleAttribute('aria-describedby', false);
        name.removeAttribute('aria-invalid');
        if (!message) return;
        name.setAttribute('aria-describedby', error.id);
        name.setAttribute('aria-invalid', 'true');
        name.focus();
    }

    async saveSubmenu() {
        const { name, description, parent, enabled } = this.dialog.querySelector('form').elements;
        if (!name.value.trim()) {
            this.showSubmenuError(this.text('submenu_name_required'));
            return;
        }
        const body = { name: name.value.trim(), description: description.value.trim(), parent_id: Number(parent.value) || null, enabled: enabled.checked };
        const id = this.editing;
        try {
            await this.queue;
            if (id) await this.request(`/groups/update?id=${id}`, 'PUT', body);
            else await this.request('/groups', 'POST', body);
        } catch (error) {
            this.showSubmenuError(error.message);
            return;
        }
        this.dialog.close();
        for (let open = body.parent_id; open; open = this.menus.get(open).parent_id) this.open.add(open);
        await this.load();
        this.announce(this.text(id ? 'submenu_saved' : 'submenu_created', { name: body.name }));
        this.changed();
    }

    async deleteSubmenu() {
        const id = this.editing;
        const name = this.menus.get(id).name;
        if (!confirm(this.text('submenu_delete_confirm', { name }))) return;
        try {
            await this.queue;
            await this.request(`/groups/delete?id=${id}`, 'DELETE');
        } catch (error) {
            this.showSubmenuError(error.message);
            return;
        }
        this.dialog.close();
        await this.load();
        this.root.querySelector('[data-layout-new]').focus();
        this.announce(this.text('submenu_deleted', { name }));
        this.changed();
    }

    async reset() {
        if (!confirm(this.text('reset_confirm'))) return;
        try {
            await this.queue;
            const menus = [...this.menus.values()].filter(menu => menu.arranged).map(menu => ({ id: menu.id, entries: null }));
            this.adopt(await this.request('/boot-menu/layout', 'PUT', { revision: this.revision, menus }));
        } catch (error) {
            this.fail(error);
            return;
        }
        this.root.querySelector('[data-layout-new]').focus();
        this.announce(this.text('reset_done'));
        this.changed();
    }
}

let bootMenuLayout = null;

document.addEventListener('DOMContentLoaded', () => {
    bootMenuLayout = new BootMenuLayout(document.getElementById('boot-menu-layout'), { changed: refreshBootMenuPage });
    new MutationObserver(() => {
        if (bootMenuLayout.menus.size) bootMenuLayout.render();
    }).observe(document.documentElement, { attributes: true, attributeFilter: ['lang'] });
});
